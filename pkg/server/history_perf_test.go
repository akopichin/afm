package server

import (
	"encoding/json"
	"testing"
	"time"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/state"
)

func TestHistory_DozensOfAssistantsDoNotMakeStatusPollScanAllLogs(t *testing.T) {
	const stageID = "impl"
	const taskCount = 40

	dir := t.TempDir()
	store, err := implstate.Open(dir, []string{stageID})
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	defer store.Close()

	seq := uint64(1)
	appendControl := func(c implstate.Control) {
		t.Helper()
		c.Seq = seq
		seq++
		c.SchemaVersion = state.ControlSchemaVersion
		if c.Time.IsZero() {
			c.Time = time.Now()
		}
		if err := store.AppendControl(&c); err != nil {
			t.Fatalf("AppendControl(%s): %v", c.Kind, err)
		}
	}

	// No task directories on purpose: a projection that reads task logs fails here instead of being slow.
	for i := 0; i < taskCount; i++ {
		taskID := "t" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		appendControl(implstate.Control{
			Kind:   "task_created",
			Actor:  state.Actor{Kind: "user"},
			Target: implstate.Target{TaskID: taskID, StageID: stageID},
			Payload: mustMarshalControl(t, implstate.TaskCreatedPayload{
				ProfileID: "reviewer", Title: "check " + taskID, Mode: "required", CreatedBy: "user",
			}),
		})
		status := "completed"
		if i == taskCount-1 {
			status = "failed" // the one genuine blocker
		}
		appendControl(implstate.Control{
			Kind:    "task_status_changed",
			Target:  implstate.Target{TaskID: taskID},
			Payload: mustMarshalControl(t, implstate.TaskStatusChangedPayload{Status: status}),
		})
	}

	if err := store.Apply(&state.Transition{
		StageID: stageID, From: state.StatusPending, To: state.StatusAwaitingAssistants, Event: "main_done",
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	rs := store.Snapshot()
	views := BuildStageViews(rs, dir, map[string]StageConfig{stageID: {}}, nil)

	var view *StageView
	for i := range views {
		if views[i].ID == stageID {
			view = &views[i]
		}
	}
	if view == nil {
		t.Fatalf("stage %q missing from StageViews", stageID)
	}
	if view.Status != state.StatusAwaitingAssistants {
		t.Fatalf("status = %v, want awaiting_assistants", view.Status)
	}
	if !view.AwaitingAssistantsBlocked {
		t.Fatal("AwaitingAssistantsBlocked = false, want true — the last (failed) task should still be blocking, " +
			"computed purely from the in-memory projection despite NO on-disk log for any of the 40 tasks existing")
	}
}

func mustMarshalControl(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
