package server

import (
	implorchestrator "github.com/akopichin/afm-engine/testkit/orchestrator"
	implstate "github.com/akopichin/afm-engine/testkit/state"

	"github.com/akopichin/afm/contracts/state"

	implbus "github.com/akopichin/afm-engine/testkit/orchestrator/bus"

	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/config"
	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/internal/testenv"
)

func TestRecovery_AutoApproveAutoAnswerQAndASurviveRestart(t *testing.T) {
	runDir := t.TempDir()
	const stageID = "plan"

	// A synthetic planning agent: writes a question, polls for afm's answer, then emits the plan as assistant
	// text.
	agentScript := filepath.Join(runDir, "planning-agent.sh")
	script := "#!/bin/bash\n" +
		"STAGE_DIR=\"$AFM_STAGE_DIR\"\n" +
		"if [ -z \"$STAGE_DIR\" ]; then echo 'no AFM_STAGE_DIR' >&2; exit 1; fi\n" +
		`printf '{"id":"q1","question":"Which approach?","options":["Option A","Option B (recommended)"],"allow_custom":true}' > "$STAGE_DIR/planning.q1.question.json"` + "\n" +
		"for i in $(seq 1 60); do\n" +
		"  if [ -f \"$STAGE_DIR/planning.q1.answer.json\" ]; then break; fi\n" +
		"  sleep 0.25\n" +
		"done\n" +
		"if [ ! -f \"$STAGE_DIR/planning.q1.answer.json\" ]; then echo 'timeout waiting for answer' >&2; exit 1; fi\n" +
		`echo '{"type":"assistant","message":{"content":[{"type":"text","text":"## Tasks\n\n- [ ] step 1\n\n## Assumptions\n\n- none\n\n## Acceptance Criteria\n\n- [ ] done\n"}]}}'` + "\n" +
		`echo '{"type":"result","subtype":"success"}'` + "\n"
	if err := os.WriteFile(agentScript, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	stages := []flow.Stage{{
		ID:          stageID,
		Name:        "Plan",
		Description: "non-interactive planning stage whose agent asks a question",
		Agents:      []flow.AgentType{flow.AgentPlanning},
		Command:     agentScript,
		AutoApprove: true,
		// Interactive left unset (false) — the auto-answer scope.
	}}

	// --- Phase 1: drive the run to completion. ---
	store, err := implstate.Open(runDir, []string{stageID})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	orch := implorchestrator.New(implorchestrator.Options{
		RunDir:          runDir,
		Stages:          stages,
		Store:           store,
		Config:          config.Default(),
		Prompts:         implorchestrator.DefaultPrompts(),
		RequireApproval: true, // proves the auto_approve branch, not a fast path
	})

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := orch.Run(ctx); err != nil {
		t.Fatalf("orch.Run: %v", err)
	}
	if got := store.Get(stageID); got != state.StatusDone {
		t.Fatalf("stage status after run = %s, want done", got)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// --- Phase 2: simulate an afm restart — reopen the SAME run dir fresh. ---
	store2, err := implstate.Open(runDir, []string{stageID})
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { store2.Close() })
	srv := New(Config{
		RedactSecrets: testenv.RedactSecrets,
		Port:          0,
		RunDir:        runDir,
		Store:         store2,
		UIBus:         implbus.NewUIBus(),
		Stages: StaticStageConfigs{
			stageID: {Interactive: false, AutoApprove: true},
		},
	})
	srv.useFakes(fakeStageActions{}, nil)

	// --- /api/status: done + auto_approve + show_dialog, recovered from the log. ---
	statusReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	statusRR := httptest.NewRecorder()
	srv.handleStatus(statusRR, statusReq)
	if statusRR.Code != http.StatusOK {
		t.Fatalf("/api/status code = %d, want 200", statusRR.Code)
	}
	var status statusResponse
	mustDecode(t, statusRR, &status)
	var sv *StageView
	for i := range status.Stages {
		if status.Stages[i].ID == stageID {
			sv = &status.Stages[i]
			break
		}
	}
	if sv == nil {
		t.Fatalf("stage %q missing from /api/status", stageID)
	}
	if sv.Status != state.StatusDone {
		t.Errorf("recovered status = %s, want done", sv.Status)
	}
	if !sv.AutoApprove {
		t.Error("recovered auto_approve = false, want true")
	}
	if !sv.ShowDialog {
		t.Error("recovered show_dialog = false, want true (dialog history present)")
	}

	// --- /api/events?stage=<id>: question + navigable auto-answer, no awaiting_user_input. ---
	eventsReq := httptest.NewRequest(http.MethodGet, "/api/events?stage="+stageID, nil)
	eventsRR := httptest.NewRecorder()
	srv.handleEvents(eventsRR, eventsReq)
	var events []feedEvent
	mustDecode(t, eventsRR, &events)

	var sawQuestion, sawNavigableAnswer bool
	for _, e := range events {
		switch e.Type {
		case string(bus.EventDialogQuestion):
			sawQuestion = true
		case string(bus.EventAutoAnswered):
			m, _ := e.Data.(map[string]any)
			if dialog, _ := m["dialog"].(bool); dialog {
				sawNavigableAnswer = true
			}
		case eventAskUser:
			t.Error("found an ask_user event: the non-interactive stage must never surface the question to a human")
		case "stage_status_changed":
			if s, _ := e.Data.(string); s == string(state.StatusAwaitingUserInput) {
				t.Error("stage entered awaiting_user_input: the question must have been auto-answered")
			}
		default:
		}
	}
	if !sawQuestion {
		t.Error("recovered feed missing dialog_question")
	}
	if !sawNavigableAnswer {
		t.Error("recovered feed missing navigable auto_answered (dialog:true)")
	}

	// --- /api/stages/<id>/dialog: full question + its auto-answered answer. ---
	dialogReq := httptest.NewRequest(http.MethodGet, "/api/stages/"+stageID+"/dialog", nil)
	dialogRR := httptest.NewRecorder()
	srv.routeStages(dialogRR, dialogReq)
	if dialogRR.Code != http.StatusOK {
		t.Fatalf("/api/stages/%s/dialog code = %d, want 200; body=%s", stageID, dialogRR.Code, dialogRR.Body.String())
	}
	var dialog []dialogUIEntry
	if err := json.Unmarshal(dialogRR.Body.Bytes(), &dialog); err != nil {
		t.Fatalf("decode dialog: %v", err)
	}
	var qa *dialogUIEntry
	for i := range dialog {
		if dialog[i].ID == "q1" {
			qa = &dialog[i]
			break
		}
	}
	if qa == nil {
		t.Fatalf("dialog missing question q1; entries=%+v", dialog)
	}
	if qa.Question == "" {
		t.Error("dialog question text is empty")
	}
	if qa.Answer == nil || *qa.Answer != "Option B" {
		t.Errorf("dialog answer = %v, want %q", qa.Answer, "Option B")
	}
	if !qa.AutoAnswered {
		t.Error("dialog answer must carry the auto_answered flag")
	}
}
