package main

import (
	implorchestrator "github.com/akopichin/afm-engine/testkit/orchestrator"
	implstate "github.com/akopichin/afm-engine/testkit/state"

	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/testkit/engine"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/server"
)

// A task attached over real HTTP, run by a real subprocess and read back over HTTP proves the whole wiring.
// The stage's agent is faked; on the host the availability gate accepts only the name "codex-as-claude".
func TestAssistants_EndToEnd_AttachRunCompleteReadBack(t *testing.T) {
	binDir := writeFakeCodexHelper(t, "pass", "Looks fine from the fake reviewer.")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	runDir := t.TempDir()
	const stageID = "work"
	stages := []flow.Stage{{ID: stageID, Name: "Work", Agents: []flow.AgentType{flow.AgentAuto}}}

	store, err := implstate.Open(runDir, []string{stageID})
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	enabled := true
	cfg := config.Default()
	cfg.Collaboration = config.CollaborationConfig{
		Enabled: &enabled,
		Profiles: map[string]config.ProfileConfig{
			"reviewer": {Title: "Reviewer", Command: "codex-as-claude", Instructions: "Review the work."},
		},
	}
	f := &flow.Flow{Name: "e2e"}

	collab := engine.StartCollaboration(store, cfg, f)
	if !collab.Policy.Enabled || collab.Registry == nil {
		t.Fatalf("collaboration runtime did not come up enabled with a registry: %+v", collab.Policy)
	}

	runner := &fakeAutoRunner{acquired: make(chan string, 1), release: make(chan struct{})}
	orch := implorchestrator.New(implorchestrator.Options{
		RunDir:             runDir,
		Stages:             stages,
		Store:              store,
		Config:             cfg,
		Prompts:            implorchestrator.DefaultPrompts(),
		Runner:             runner,
		AssistantsEnabled:  collab.Policy.Enabled,
		AssistantsRegistry: collab.Registry,
	})

	// Same composition as startDashboard, which always binds the configured port; the test needs an ephemeral one.
	control := engine.StageControlFor(orch, runDir, store)
	collabAPI := engine.CollaborationOf(orch)
	srv := server.New(server.Config{
		RedactSecrets:    testenv.RedactSecrets,
		Port:             0,
		RunDir:           runDir,
		Store:            store,
		UIBus:            orch.UIBus(),
		Actions:          control,
		Secondary:        control,
		FlowActions:      orch,
		Stages:           registryStageProvider{reader: orchStages{orch}},
		AssistantActions: collaborationActions{collabAPI},
		AssistantsReader: collaborationReader{collabAPI},
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	addr, err := srv.StartOn(listener)
	if err != nil {
		t.Fatalf("srv.StartOn: %v", err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	baseURL := "http://" + addr

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- orch.Run(ctx) }()

	// Wait for running so Attach takes the "parent already active" branch.
	select {
	case <-runner.acquired:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the stage to start")
	}

	attachBody, _ := json.Marshal(map[string]string{
		"request_id": "req-1", "profile_id": "reviewer", "title": "Sanity check",
		"instruction": "Please take a look.",
	})
	taskID := postAssistant(t, baseURL, "/api/stages/"+stageID+"/assistants", attachBody)

	deadline := time.Now().Add(15 * time.Second)
	var finalStatus string
	var finalReadonlyEnforcement string
	for time.Now().Before(deadline) {
		var out struct {
			Tasks []server.AssistantTaskView `json:"tasks"`
		}
		fetchJSON(t, baseURL+"/api/stages/"+stageID+"/assistants", &out)
		for _, tv := range out.Tasks {
			if tv.ID == taskID {
				finalStatus = tv.Status
				finalReadonlyEnforcement = tv.ReadonlyEnforcement
			}
		}
		if finalStatus == string(assistants.StatusCompleted) || finalStatus == string(assistants.StatusFailed) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if finalStatus != string(assistants.StatusCompleted) {
		t.Fatalf("task final status (via HTTP) = %q, want %q", finalStatus, assistants.StatusCompleted)
	}

	// Computed, not hardcoded: the enforcement differs between a bare host and a container.
	wantEnforcement := config.HelperReadonlyEnforcement("codex-as-claude", cfg)
	if wantEnforcement == "" {
		t.Fatal("test setup: config.HelperReadonlyEnforcement(\"codex-as-claude\", cfg) returned empty — test cannot assert a meaningful expectation")
	}
	if finalReadonlyEnforcement == "" {
		t.Fatal("AssistantTaskView.ReadonlyEnforcement (via HTTP) is empty — the audit trail's read-only guarantee was never wired through")
	}
	if finalReadonlyEnforcement != wantEnforcement {
		t.Fatalf("AssistantTaskView.ReadonlyEnforcement (via HTTP) = %q, want %q", finalReadonlyEnforcement, wantEnforcement)
	}

	var evOut struct {
		Events []server.AssistantEventView `json:"events"`
	}
	fetchJSON(t, baseURL+"/api/assistants/"+taskID+"/events", &evOut)
	var sawCreated, sawCompleted bool
	var sawResult bool
	var resultVerdict, resultSummary string
	for _, e := range evOut.Events {
		switch e.Type {
		case "task_created":
			sawCreated = true
		case "task_status_changed":
			if m, ok := e.Data.(map[string]any); ok {
				if s, _ := m["status"].(string); s == string(assistants.StatusCompleted) {
					sawCompleted = true
				}
			}
		case "task_result":
			sawResult = true
			if m, ok := e.Data.(map[string]any); ok {
				resultVerdict, _ = m["verdict"].(string)
				resultSummary, _ = m["summary"].(string)
			}
		default:
		}
	}
	if !sawCreated {
		t.Error("task event history (via HTTP) is missing task_created")
	}
	if !sawCompleted {
		t.Error("task event history (via HTTP) is missing task_status_changed -> completed")
	}
	// The verdict and summary must be visible through the HTTP read path, not just persisted.
	if !sawResult {
		t.Fatal("task event history (via HTTP) is missing a task_result event")
	}
	if resultVerdict != string(assistants.VerdictPass) {
		t.Errorf("task_result event verdict (via HTTP) = %q, want %q", resultVerdict, assistants.VerdictPass)
	}
	if resultSummary != "Looks fine from the fake reviewer." {
		t.Errorf("task_result event summary (via HTTP) = %q, want %q", resultSummary, "Looks fine from the fake reviewer.")
	}

	// The task's outcome never touches the stage's FSM status.
	close(runner.release)
	select {
	case runErr := <-runDone:
		if runErr != nil {
			t.Fatalf("orch.Run: %v", runErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for orch.Run to return")
	}
	if got := store.Get(stageID); got != state.StatusDone {
		t.Fatalf("stage status = %s, want done (the advisory task must not affect it)", got)
	}

	// Proof the helper really ran, not just that the status flipped.
	resultPath := filepath.Join(runDir, "assistants", taskID, "result.json")
	raw, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("read persisted result.json: %v", err)
	}
	var result assistants.Result
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode persisted result.json: %v", err)
	}
	if result.Verdict != assistants.VerdictPass {
		t.Errorf("persisted result verdict = %q, want %q", result.Verdict, assistants.VerdictPass)
	}
}

// Blocks until release, then writes execution_summary.md, which autonomous completion requires.
type fakeAutoRunner struct {
	acquired chan string
	release  chan struct{}
}

func (r *fakeAutoRunner) RunPlanning(_ context.Context, _, _, outFile, _ string) error {
	// Defensive: AgentAuto stages never call this.
	return os.WriteFile(outFile, []byte("## Tasks\n- x\n"), 0o644)
}

func (r *fakeAutoRunner) RunJSONQuery(_ context.Context, _ string) ([]byte, error) { return nil, nil }

func (r *fakeAutoRunner) RunAgent(ctx context.Context, _, _, _, logFile string) error {
	stageDir := filepath.Dir(logFile)
	select {
	case r.acquired <- stageDir:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-r.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return os.WriteFile(filepath.Join(stageDir, "execution_summary.md"), []byte("# Summary\n\nDone.\n"), 0o644)
}

// The name is the one the host trusts; emits one assistants-result envelope and a success line.
func writeFakeCodexHelper(t *testing.T, verdict, summary string) string {
	t.Helper()
	resultJSON, err := json.Marshal(map[string]any{
		"schema_version": 1, "kind": "result", "verdict": verdict, "summary": summary,
	})
	if err != nil {
		t.Fatal(err)
	}
	assistantLine, err := json.Marshal(map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(resultJSON)}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat <<'EOF'\n" + string(assistantLine) + "\nEOF\n" +
		`echo '{"type":"result","subtype":"success"}'` + "\n"
	dir := t.TempDir()
	p := filepath.Join(dir, "codex-as-claude")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// With the dashboard's own Origin, as the browser sends it.
func postAssistant(t *testing.T, baseURL, path string, body []byte) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", baseURL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s status = %d, body=%s", path, resp.StatusCode, b)
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode attach response %s: %v", b, err)
	}
	if out.TaskID == "" {
		t.Fatal("attach response carried an empty task_id")
	}
	return out.TaskID
}

func fetchJSON(t *testing.T, url string, out any) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec // test-only, url is built from a loopback test server address
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, body=%s", url, resp.StatusCode, b)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("decode %s: %v, body=%s", url, err, b)
	}
}
