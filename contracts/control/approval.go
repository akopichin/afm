package control

import (
	"fmt"
	"strings"
)

// ApprovalRevision is opaque: only the engine binds it to an approval generation and plan.
type ApprovalRevision string

// ApprovalSnapshot binds reviewed content to run, stage and generation; unavailable if not consistent.
type ApprovalSnapshot struct {
	RunID        string           `json:"run_id"`
	StageID      string           `json:"stage_id"`
	Revision     ApprovalRevision `json:"revision"`
	PlanMarkdown string           `json:"plan_markdown"`
}

// ApproveExpectedRequest must be checked atomically with the transition, never as a preflight read.
type ApproveExpectedRequest struct {
	RunID            string           `json:"run_id"`
	StageID          string           `json:"stage_id"`
	ExpectedRevision ApprovalRevision `json:"expected_revision"`
}

// Validate checks identifiers only, not currency or authorization.
func (r ApproveExpectedRequest) Validate() error {
	for _, field := range []struct{ name, value string }{
		{"run_id", r.RunID},
		{"stage_id", r.StageID},
		{"expected_revision", string(r.ExpectedRevision)},
	} {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("%s is required", field.name)
		}
	}
	return nil
}

// ApproveExpectedResult acknowledges a commit; not a dedup receipt, so a retry may report a conflict.
type ApproveExpectedResult struct {
	RunID            string           `json:"run_id"`
	StageID          string           `json:"stage_id"`
	ApprovedRevision ApprovalRevision `json:"approved_revision"`
	TransitionSeq    uint64           `json:"transition_seq"`
}

const (
	CodeApprovalStale       = "approval_stale"
	CodeApprovalRunChanged  = "approval_run_changed"
	CodeApprovalUnavailable = "approval_unavailable"
)
