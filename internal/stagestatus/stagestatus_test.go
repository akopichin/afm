package stagestatus_test

import (
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
)

func runWith(id string, st state.StageState) state.RunState {
	return state.RunState{
		Stages:     map[string]state.StageState{id: st},
		StageNames: map[string]string{id: "Recorded name"},
	}
}

func waitingQuota() *state.QuotaWait {
	return &state.QuotaWait{
		Provider: "claude", Source: "structured",
		Until: time.Date(2026, 1, 2, 3, 4, 5, 900, time.FixedZone("x", 3600)),
	}
}

func TestProjectNameFallsBackToRecordedName(t *testing.T) {
	rs := runWith("a", state.StageState{Status: state.StatusRunning})
	if got := stagestatus.Project(rs, "a", stagestatus.Settings{Name: "Configured"}).Name; got != "Configured" {
		t.Fatalf("name = %q", got)
	}
	if got := stagestatus.Project(rs, "a", stagestatus.Settings{}).Name; got != "Recorded name" {
		t.Fatalf("fallback name = %q", got)
	}
}

func TestProjectPausedFromOnlyWhilePaused(t *testing.T) {
	paused := runWith("a", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusRunning})
	if got := stagestatus.Project(paused, "a", stagestatus.Settings{}).PausedFrom; got != state.StatusRunning {
		t.Fatalf("paused_from while paused = %q", got)
	}
	resumed := runWith("a", state.StageState{Status: state.StatusRunning, PausedFrom: state.StatusRunning})
	if got := stagestatus.Project(resumed, "a", stagestatus.Settings{}).PausedFrom; got != "" {
		t.Fatalf("stale paused_from leaked: %q", got)
	}
}

func TestProjectQuota(t *testing.T) {
	tests := []struct {
		name string
		st   state.StageState
		want bool
	}{
		{"awaiting quota", state.StageState{Status: state.StatusAwaitingQuota, Quota: waitingQuota()}, true},
		{"paused out of quota wait", state.StageState{
			Status: state.StatusPaused, PausedFrom: state.StatusAwaitingQuota, Quota: waitingQuota()}, true},
		{"resumed keeps no quota", state.StageState{Status: state.StatusRunning, Quota: waitingQuota()}, false},
		{"paused from running", state.StageState{
			Status: state.StatusPaused, PausedFrom: state.StatusRunning, Quota: waitingQuota()}, false},
		{"series counter only", state.StageState{
			Status: state.StatusAwaitingQuota, Quota: &state.QuotaWait{Provider: "claude", Waits: 2}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stagestatus.Project(runWith("a", tt.st), "a", stagestatus.Settings{}).Quota
			if (got != nil) != tt.want {
				t.Fatalf("quota = %+v, want present=%v", got, tt.want)
			}
		})
	}
}

func TestNewQuotaViewIsUTCAtSecondPrecision(t *testing.T) {
	got := stagestatus.NewQuotaView(waitingQuota())
	want := time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC)
	if !got.Until.Equal(want) || got.Until.Location() != time.UTC {
		t.Fatalf("until = %v, want %v", got.Until, want)
	}
	if !got.ResetAt.IsZero() {
		t.Fatalf("reset_at = %v, want zero", got.ResetAt)
	}
}

func TestProjectPreCompletion(t *testing.T) {
	round := func(d state.PreCompletionDecision) *state.PreCompletionRound {
		return &state.PreCompletionRound{ID: "r1", Phase: "execution", CorrectionCount: 1, Decision: d}
	}
	tests := []struct {
		name        string
		st          state.StageState
		wantRound   bool
		wantBlocked bool
	}{
		{"no round", state.StageState{Status: state.StatusAwaitingPreCompletion}, false, false},
		{"reviewing", state.StageState{
			Status: state.StatusAwaitingPreCompletion, PreCompletion: round(state.PreCompletionReviewing)}, true, false},
		{"needs decision blocks", state.StageState{
			Status: state.StatusAwaitingPreCompletion, PreCompletion: round(state.PreCompletionNeedsDecision)}, true, true},
		{"needs decision while paused is shown but not blocking", state.StageState{
			Status: state.StatusPaused, PausedFrom: state.StatusAwaitingPreCompletion,
			PreCompletion: round(state.PreCompletionNeedsDecision)}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stagestatus.Project(runWith("a", tt.st), "a", stagestatus.Settings{PreCompletionMaxFailures: 3})
			if (got.PreCompletion != nil) != tt.wantRound || got.PreCompletionBlocked != tt.wantBlocked {
				t.Fatalf("facts = %+v", got)
			}
			if got.PreCompletion != nil && got.PreCompletion.MaxFailures != 3 {
				t.Fatalf("max_failures = %d", got.PreCompletion.MaxFailures)
			}
		})
	}
}

func TestProjectKeepsExplicitZeroLimit(t *testing.T) {
	st := state.StageState{
		Status:        state.StatusAwaitingPreCompletion,
		PreCompletion: &state.PreCompletionRound{ID: "r1", Decision: state.PreCompletionReviewing},
	}
	got := stagestatus.Project(runWith("a", st), "a", stagestatus.Settings{PreCompletionMaxFailures: 0})
	if got.PreCompletion == nil || got.PreCompletion.MaxFailures != 0 {
		t.Fatalf("pre_completion = %+v", got.PreCompletion)
	}
}

func TestProjectAssistantsBlocked(t *testing.T) {
	failedRequired := state.AssistantsState{
		Tasks: map[assistants.TaskID]*state.TaskState{
			"t1": {Task: assistants.Task{ID: "t1", RootStageID: "a", Mode: assistants.ModeRequired, Status: assistants.StatusFailed}},
		},
		ByRootStage: map[string][]assistants.TaskID{"a": {"t1"}},
	}
	tests := []struct {
		name   string
		status state.StageStatus
		as     state.AssistantsState
		want   bool
	}{
		{"failed required helper blocks", state.StatusAwaitingAssistants, failedRequired, true},
		{"no helper to decide on", state.StatusAwaitingAssistants, state.AssistantsState{}, false},
		{"a stage that is not waiting is not blocked", state.StatusRunning, failedRequired, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := runWith("a", state.StageState{Status: tt.status})
			rs.Assistants = tt.as
			if got := stagestatus.Project(rs, "a", stagestatus.Settings{}).AssistantsBlocked; got != tt.want {
				t.Fatalf("AssistantsBlocked = %v, want %v", got, tt.want)
			}
		})
	}
}
