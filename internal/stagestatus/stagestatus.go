// Package stagestatus projects the stage facts that HTTP and MCP show identically, from run state alone.
package stagestatus

import (
	"time"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/state"
)

type QuotaView struct {
	Provider string `json:"provider"`
	Window   string `json:"window,omitempty"`
	//
	Source string `json:"source"`
	// Until is absent while the limit cannot be waited out.
	Until time.Time `json:"until,omitzero"`
	// ResetAt is absent when unknown.
	ResetAt time.Time `json:"reset_at,omitzero"`
	// PauseReason: exceeds_max_wait, no_reset or max_waits.
	PauseReason string `json:"pause_reason,omitempty"`
}

// nil also when only the series counter is left after work resumed.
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

// Second precision: the client parses plain RFC3339.
func quotaViewTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// MaxFailures comes from the stage configuration: the round does not store its budget.
type PreCompletionView struct {
	RoundID         string                      `json:"round_id"`
	Phase           string                      `json:"phase"`
	Decision        state.PreCompletionDecision `json:"decision"`
	CorrectionCount int                         `json:"correction_count"`
	MaxFailures     int                         `json:"max_failures"`
	TaskIDs         []assistants.TaskID         `json:"task_ids"`
}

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

type Settings struct {
	// Empty falls back to the name recorded in the run state.
	Name string
	// An explicit zero is kept.
	PreCompletionMaxFailures int
	StagesFrom               string
}

type Facts struct {
	ID                   string
	Name                 string
	Status               state.StageStatus
	PausedFrom           state.StageStatus
	Quota                *QuotaView
	PreCompletion        *PreCompletionView
	PreCompletionBlocked bool
	AssistantsBlocked    bool
	StagesFrom           string
	// Hidden stages are left out of what a person reads and counts.
	Hidden bool
}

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
