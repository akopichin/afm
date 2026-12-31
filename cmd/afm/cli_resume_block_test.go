package main

import (
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/state"
)

// A stage parked in awaiting_assistants must name the blocking task and how to unblock it.
func TestCli_DisabledFeatureExplainsResumeBlock(t *testing.T) {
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

	assertExplains := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error — the stage is not in the status this command requires")
		}
		msg := err.Error()
		if strings.Contains(msg, "not failed") || strings.Contains(msg, "not awaiting_approval") {
			t.Fatalf("got the bare generic status-mismatch message, want an explanation naming the blocker: %q", msg)
		}
		if !strings.Contains(msg, "sec-1") {
			t.Fatalf("error does not name the blocking task: %q", msg)
		}
		if !strings.Contains(msg, "waive") {
			t.Fatalf("error does not explain the waive option: %q", msg)
		}
		if !strings.Contains(msg, "collaboration") {
			t.Fatalf("error does not mention re-enabling collaboration: %q", msg)
		}
	}

	t.Run("retry", func(t *testing.T) {
		_, err := runOffline(t, newRetryCmd(), "impl")
		assertExplains(t, err)
	})
	t.Run("approve", func(t *testing.T) {
		_, err := runOffline(t, newApproveCmd(), "impl")
		assertExplains(t, err)
	})
	t.Run("revise", func(t *testing.T) {
		_, err := runOffline(t, newReviseCmd(), "impl", "--feedback", "please fix")
		assertExplains(t, err)
	})
}
