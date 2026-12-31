package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
)

// Built by hand: package main cannot reach pkg/state's unexported AppendControl helpers.
func appendControlLine(t *testing.T, runDir string, seq uint64, c implstate.Control) {
	t.Helper()
	c.Seq = seq
	c.SchemaVersion = state.ControlSchemaVersion
	if c.Time.IsZero() {
		c.Time = time.Now()
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	f, err := os.OpenFile(filepath.Join(runDir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
}

func TestCheck_ShowsAwaitingAssistantsAndBlockingTask(t *testing.T) {
	chdirTemp(t)
	runDir := makeRunState(t, "flow-20260101-120000", "impl", state.StatusAwaitingAssistants)

	appendControlLine(t, runDir, 2, implstate.Control{
		Kind:   "task_created",
		Actor:  state.Actor{Kind: "user"},
		Target: implstate.Target{TaskID: "sec-1", StageID: "impl"},
		Payload: mustJSON(t, implstate.TaskCreatedPayload{
			ProfileID: "security-reviewer",
			Title:     "Security pass on the new endpoint",
			Mode:      "required",
			CreatedBy: "user",
		}),
	})
	appendControlLine(t, runDir, 3, implstate.Control{
		Kind:    "task_status_changed",
		Target:  implstate.Target{TaskID: "sec-1"},
		Payload: mustJSON(t, implstate.TaskStatusChangedPayload{Status: "failed", Reason: "helper process crashed"}),
	})

	stdout := captureStdout(t, func() {
		cmd := newCheckCmd()
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(stdout, "awaiting_assistants") {
		t.Fatalf("expected the bare status in output, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "sec-1") {
		t.Fatalf("expected the blocking task id sec-1 in output, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "security-reviewer") {
		t.Fatalf("expected the blocking task's profile id in output, got:\n%s", stdout)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// check is driven by the event log, not flow.yaml, so runtime-added stages must show.
func TestCheck_ReadsDynamicStageIds(t *testing.T) {
	chdirTemp(t)
	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")

	store, err := implstate.Open(runDir, []string{"a"})
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	op := implstate.StageGraphOperation{
		ID: "add-n",
		Payload: implstate.StageGraphPayload{
			Stage: flow.Stage{ID: "n", DependsOn: []string{"a"}},
			Order: []string{"a", "n"},
		},
	}
	if _, err := store.AddStageToGraph(op); err != nil {
		t.Fatalf("AddStageToGraph: %v", err)
	}
	store.Close()

	stdout := captureStdout(t, func() {
		cmd := newCheckCmd()
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(stdout, "\nn ") && !strings.Contains(stdout, "\nn\t") {
		// Match the first column: the id may occur as a substring elsewhere.
		found := false
		for _, line := range strings.Split(stdout, "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && fields[0] == "n" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected dynamically-added stage %q as a row in check output, got:\n%s", "n", stdout)
		}
	}
}

// The round is seeded by the journal's own park transition, read back through replay.
func TestCheck_ShowsPreCompletionRound(t *testing.T) {
	chdirTemp(t)
	runDir := makeRunState(t, "flow-20260101-120000", "impl", state.StatusAwaitingPreCompletion)
	line := `{"seq":1,"time":"2026-01-01T12:00:00Z","stage_id":"impl","from":"pending","to":"awaiting_pre_completion",` +
		`"event":"await_pre_completion","pre_completion":{"schema_version":1,"task_ids":["t-1"],"decision":"reviewing"}}` + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout := captureStdout(t, func() {
		if err := newCheckCmd().Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(stdout, "awaiting_pre_completion") {
		t.Fatalf("status missing:\n%s", stdout)
	}
	if !strings.Contains(stdout, "pre-completion round-1: reviewing, 0 corrections") {
		t.Fatalf("round note missing:\n%s", stdout)
	}
	// The longest status must not push the next column out of line.
	if !strings.Contains(stdout, "awaiting_pre_completion"+colorReset+"  ") {
		t.Fatalf("status column too narrow:\n%s", stdout)
	}
	if statusColor(state.StatusAwaitingPreCompletion) != colorYellow {
		t.Fatal("awaiting_pre_completion must be yellow")
	}
}
