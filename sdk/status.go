package afmsdk

import (
	"context"
	"time"
)

// StageStatus mirrors afm's internal stage FSM status, duplicated here as a plain string type so this
// module has no dependency on afm's Go packages.
type StageStatus string

const (
	StagePending           StageStatus = "pending"
	StagePlanning          StageStatus = "planning"
	StageAwaitingApproval  StageStatus = "awaiting_approval"
	StageRevising          StageStatus = "revising"
	StageReady             StageStatus = "ready"
	StageRunning           StageStatus = "running"
	StageRetrying          StageStatus = "retrying"
	StageAwaitingUserInput StageStatus = "awaiting_user_input"
	StageDone              StageStatus = "done"
	StageFailed            StageStatus = "failed"
	StageHookFailed        StageStatus = "hook_failed"
	// StageAwaitingAssistants (afm's helper-agents feature, dev-plan.md Stage 7/T7.1): a stage whose main
	// work is done but whose completion barrier is still waiting on a required helper task. Neither Done nor
	// Failed — an SDK consumer polling Status in a loop must be able to tell this apart from "still running"
	// or "actually stuck", rather than seeing an unrecognized raw string.
	StageAwaitingAssistants StageStatus = "awaiting_assistants"
	StageAwaitingPeer       StageStatus = "awaiting_peer"
	// StageAwaitingPreCompletion: required helpers review the author's result before verify.
	StageAwaitingPreCompletion StageStatus = "awaiting_pre_completion"
	StagePaused                StageStatus = "paused"
	// StageAwaitingQuota waits for a provider's usage limit; see StageView.Quota and Run.ResetLimit.
	StageAwaitingQuota StageStatus = "awaiting_quota"
)

// Values of RunStatus.RunState. Finished, Failed and Interrupted are terminal.
const (
	RunStateRunning     = "running"
	RunStateFinished    = "finished"
	RunStateFailed      = "failed"
	RunStateInterrupted = "interrupted"
)

// PreCompletionView is the pre-completion review round of a stage. Decision is reviewing, needs_decision,
// correct, verify or fail.
type PreCompletionView struct {
	RoundID         string   `json:"round_id"`
	Phase           string   `json:"phase"`
	Decision        string   `json:"decision"`
	CorrectionCount int      `json:"correction_count"`
	MaxFailures     int      `json:"max_failures"`
	TaskIDs         []string `json:"task_ids"`
}

// QuotaView is the usage-limit wait of a stage. Until is when afm resumes it by itself; PauseReason says why the
// limit cannot be waited out, and then the stage is paused.
type QuotaView struct {
	Provider    string     `json:"provider"`
	Until       *time.Time `json:"until,omitempty"`
	PauseReason string     `json:"pause_reason,omitempty"`
}

// StageView is the dashboard's joined runtime and configuration view. It has
// updated_at but no per-stage sequence or conditional action token.
type StageView struct {
	ID                        string      `json:"id"`
	Name                      string      `json:"name,omitempty"`
	Status                    StageStatus `json:"status"`
	UpdatedAt                 time.Time   `json:"updated_at"`
	Interactive               bool        `json:"interactive"`
	Autonomous                bool        `json:"autonomous"`
	AutoApprove               bool        `json:"auto_approve"`
	HasDialog                 bool        `json:"has_dialog"`
	IsScript                  bool        `json:"is_script"`
	PausedFrom                StageStatus `json:"paused_from,omitempty"`
	ShowPlan                  bool        `json:"show_plan"`
	ShowDialog                bool        `json:"show_dialog"`
	Buttons                   []string    `json:"buttons,omitempty"`
	AwaitingAssistantsBlocked bool        `json:"awaiting_assistants_blocked,omitempty"`
	// PreCompletion is set once a review round is recorded; PreCompletionBlocked only while it waits for a person.
	PreCompletion        *PreCompletionView `json:"pre_completion,omitempty"`
	PreCompletionBlocked bool               `json:"pre_completion_blocked,omitempty"`
	// StagesFrom marks an insertion point, which only adds the stages of this plan file to the run. While Hidden it is
	// no work to show or count; a failed one has the reason in FailureReason.
	StagesFrom    string `json:"stages_from,omitempty"`
	Hidden        bool   `json:"hidden,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
	// Quota is set while the stage waits for a usage limit or is paused out of such a wait.
	Quota *QuotaView `json:"quota,omitempty"`
}

type Capabilities struct {
	FileBrowser   bool `json:"file_browser"`
	SideAgent     bool `json:"side_agent"`
	Collaboration bool `json:"collaboration"`
	AddStage      bool `json:"add_stage"`
	// Budgets is true when the run serves the budgets API; BudgetExport when a limit can be saved to the flow
	// file. Both are false for an afm that predates budgets.
	Budgets      bool `json:"budgets"`
	BudgetExport bool `json:"budget_export"`
}

// RunStatus is a snapshot of a run's flow name and per-stage statuses.
type RunStatus struct {
	FlowName     string
	RunID        string
	StartedAt    time.Time
	RunState     string
	EndedAt      *time.Time
	LastSeq      uint64
	Capabilities Capabilities
	StageViews   []StageView
	Stages       map[string]StageStatus
	// Done is true when the run has at least one stage and every stage is StageDone.
	Done bool
	// Failed is true when any stage is StageFailed or StageHookFailed.
	Failed bool
}

type statusWire struct {
	FlowName     string       `json:"flow_name"`
	RunID        string       `json:"run_id,omitempty"`
	StartedAt    time.Time    `json:"started_at"`
	RunState     string       `json:"run_status,omitempty"`
	EndedAt      *time.Time   `json:"ended_at,omitempty"`
	LastSeq      uint64       `json:"last_seq"`
	Capabilities Capabilities `json:"capabilities"`
	Stages       []StageView  `json:"stages"`
}

// Status fetches the current run status from afm's own dashboard API
// (GET /api/status on the run's isolated --port).
func (r *Run) Status(ctx context.Context) (RunStatus, error) {
	var wire statusWire
	if err := r.getJSON(ctx, "/api/status", &wire); err != nil {
		return RunStatus{}, err
	}

	out := RunStatus{
		FlowName: wire.FlowName, RunID: wire.RunID, StartedAt: wire.StartedAt,
		RunState: wire.RunState, EndedAt: wire.EndedAt, LastSeq: wire.LastSeq,
		Capabilities: wire.Capabilities, StageViews: wire.Stages,
		Stages: make(map[string]StageStatus, len(wire.Stages)),
	}
	allDone := len(wire.Stages) > 0
	for _, s := range wire.Stages {
		st := s.Status
		out.Stages[s.ID] = st
		if st == StageFailed || st == StageHookFailed {
			out.Failed = true
		}
		if st != StageDone {
			allDone = false
		}
	}
	out.Done = allDone
	return out, nil
}
