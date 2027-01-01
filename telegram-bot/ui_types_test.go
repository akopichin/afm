package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestUIIntentContract(t *testing.T) {
	updated := time.Date(2026, 10, 20, 8, 30, 0, 0, time.UTC)
	want := Intent{
		Kind: IntentAnswerQuestion, RunKey: RunKey("run-1"), StageID: "stage-1",
		ThreadID: "thread-1", InReplyTo: "message-1", QuestionID: "question-1",
		QuestionPhase: "planning", QuestionDigest: "question-digest", ProfileID: "profile-1",
		Scope: "stage", Mode: "required", Filter: "all", PlanDigest: "plan-digest",
		ExpectedStatus: "awaiting_approval", StageUpdatedAt: updated,
		RecipientIDs: []string{"agent-1", "agent-2"}, OptionValue: "save-draft",
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Intent
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("intent lost its exact action context: got %#v, want %#v", got, want)
	}
	if CallbackDataLimit != 64 {
		t.Fatalf("Telegram callback data is limited to 64 bytes, got %d", CallbackDataLimit)
	}
	if len(encoded) <= CallbackDataLimit {
		t.Fatal("test intent must require a short persisted callback ID")
	}
}
