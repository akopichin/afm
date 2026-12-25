// Package stagestatus projects the stage facts that HTTP and MCP show identically, from run state alone.
package stagestatus

import (
	"time"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/state"
)

// QuotaView is the shared dashboard view of a usage-limit wait, for a stage and for a parked helper task.
// Times are RFC3339 UTC; journal bookkeeping of state.QuotaWait is deliberately left out.
type QuotaView struct {
	Provider string `json:"provider"`
	Window   string `json:"window,omitempty"`
	// Source is where the wait came from: structured, text, probe or provider_hold.
	Source string `json:"source"`
	// Until is when the work wakes; absent while the limit cannot be waited out (PauseReason set).
	Until time.Time `json:"until,omitzero"`
	// ResetAt is the reset the provider reported; absent when unknown.
	ResetAt time.Time `json:"reset_at,omitzero"`
	// PauseReason is set when the limit cannot be waited out: exceeds_max_wait, no_reset or max_waits.
	PauseReason string `json:"pause_reason,omitempty"`
}

// NewQuotaView projects a park for clients; nil for no park, or a quota that no longer describes a wait (only the
// series counter is left after the work resumed).
func NewQuotaView(q *state.QuotaWait) *QuotaView {
	if q == nil || (q.Until.IsZero() && q.PauseReason == "") {
		return nil
	}
	return &QuotaView{
		Provider:    q.Provider,
		Window:      q.Window,
		Source:      q.Source,
		Until:       quotaViewTime(q.Until),
		ResetAt:     quotaViewTime(q.ResetAt),
		PauseReason: q.PauseReason,
	}
}

// quotaViewTime is t in UTC at second precision: the client parses plain RFC3339, and the jitter of an until is
// sub-second noise.
func quotaViewTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// PreCompletionView is the client form of state.PreCompletionRound. MaxFailures comes from the stage
// configuration, because the round does not store its budget.
type PreCompletionView struct {
	RoundID         string                      `json:"round_id"`
	Phase           string                      `json:"phase"`
	Decision        state.PreCompletionDecision `json:"decision"`
	CorrectionCount int                         `json:"correction_count"`
	MaxFailures     int                         `json:"max_failures"`
	TaskIDs         []assistants.TaskID         `json:"task_ids"`
}

// NewPreCompletionView projects a round for clients; nil when the stage has none.
func NewPreCompletionView(round *state.PreCompletionRound, maxFailures int) *PreCompletionView {
	if round == nil {
		return nil
	}
	return &PreCompletionView{
		RoundID:         round.ID,
		Phase:           round.Phase,
		Decision:        round.Decision,
		CorrectionCount: round.CorrectionCount,
		MaxFailures:     maxFailures,
		TaskIDs:         round.TaskIDs,
	}
}

// Settings is the configuration the projection needs; the state alone does not store it.
type Settings struct {
	// Name is the configured display name; empty falls back to the name recorded in the run state.
	Name string
	// PreCompletionMaxFailures is the stage's correction budget; an explicit zero is kept.
	PreCompletionMaxFailures int
	// StagesFrom is set for an insertion point only.
	StagesFrom string
}

// Facts are the stage facts shared by the HTTP status and the MCP run status.
type Facts struct {
	ID     string
	Name   string
	Status state.StageStatus
	// PausedFrom is set only while the stage is paused.
	PausedFrom    state.StageStatus
	Quota         *QuotaView
	PreCompletion *PreCompletionView
	// PreCompletionBlocked is true only while the round waits for a person (awaiting_pre_completion + needs_decision).
	PreCompletionBlocked bool
	// AssistantsBlocked is true only while a required helper waits for a person (awaiting_assistants).
	AssistantsBlocked bool
	StagesFrom        string
	// Hidden stages are left out of what a person reads and counts.
	Hidden bool
}

// Project derives the shared facts of stage id from the run state and its settings.
func Project(rs state.RunState, id string, s Settings) Facts {
	st := rs.Stages[id]
	name := s.Name
	if name == "" {
		name = rs.StageNames[id]
	}
	pausedFrom := state.StageStatus("")
	if st.Status == state.StatusPaused {
		pausedFrom = st.PausedFrom
	}
	return Facts{
		ID:            id,
		Name:          name,
		Status:        st.Status,
		PausedFrom:    pausedFrom,
		Quota:         NewQuotaView(implorchestrator.StageQuota(st)),
		PreCompletion: NewPreCompletionView(st.PreCompletion, s.PreCompletionMaxFailures),
		PreCompletionBlocked: st.Status == state.StatusAwaitingPreCompletion &&
			st.PreCompletion != nil && st.PreCompletion.Decision == state.PreCompletionNeedsDecision,
		AssistantsBlocked: st.Status == state.StatusAwaitingAssistants && rs.Assistants.NeedsHumanDecision(id),
		StagesFrom:        s.StagesFrom,
		Hidden:            HidesPoint(s.StagesFrom, st.Status),
	}
}
