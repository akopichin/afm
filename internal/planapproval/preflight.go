// Package planapproval holds the rule shared by every transport before a plan is approved.
package planapproval

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/control"
)

type SnapshotReader interface {
	ApprovalSnapshot(ctx context.Context, stageID string) (control.ApprovalSnapshot, error)
}

// Preflight checks that a transport can show the named plan unchanged: the revision covers raw bytes, not
// displayability. ApproveExpected's atomic check must still follow.
func Preflight(ctx context.Context, snapshots SnapshotReader, req control.ApproveExpectedRequest) (control.ApprovalSnapshot, error) {
	snap, err := snapshots.ApprovalSnapshot(ctx, req.StageID)
	var ee *engine.Error
	if errors.As(err, &ee) && ee.Kind == engine.KindInvalid {
		// ApproveExpected itself reports this as stale.
		return control.ApprovalSnapshot{}, Conflict(control.CodeApprovalStale, "the stage is no longer waiting for approval")
	}
	switch {
	case err != nil:
		return control.ApprovalSnapshot{}, err
	case snap.RunID != req.RunID:
		return control.ApprovalSnapshot{}, Conflict(control.CodeApprovalRunChanged, "run_id does not match the run served here")
	case snap.StageID != req.StageID || !utf8.ValidString(snap.PlanMarkdown):
		return control.ApprovalSnapshot{}, Conflict(control.CodeApprovalUnavailable, "the plan cannot be shown unchanged")
	case snap.Revision != req.ExpectedRevision:
		return control.ApprovalSnapshot{}, Conflict(control.CodeApprovalStale, "the plan changed since it was read")
	}
	return snap, nil
}

func Conflict(code, message string) *engine.Error {
	return &engine.Error{Kind: engine.KindConflict, Code: code, Message: message}
}
