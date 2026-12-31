package server

import (
	"context"

	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
)

// StageActions are implemented by engine.StageControl. Failures are *engine.Error.
type StageActions interface {
	Approve(ctx context.Context, stageID string) error
	Revise(ctx context.Context, stageID, feedback string) error
	// Check* report why the stage cannot take the command, so a bad stage is reported before a bad body.
	CheckRevise(stageID string) error
	CheckButton(stageID string) error
	CheckPreNote(stageID string) error
	Retry(ctx context.Context, stageID string) error
	Pause(ctx context.Context, stageID string) error
	Continue(ctx context.Context, stageID string) error
	// ResetLimit returns how many stages and helper tasks it woke.
	ResetLimit(ctx context.Context, provider string) (int, error)
	Button(ctx context.Context, stageID, name string) error
	// Empty text removes the note.
	SetPreNote(stageID, note string) error
	// ext is ".png", ".jpg", ".webp" or ".gif"; the path returned is absolute.
	SaveAttachment(stageID, ext string, data []byte) (path string, err error)
	Answer(stageID, phase, qID, answer string, fromOptions bool) error
	CancelDialog(stageID string) error
}

// ApprovalActions is separate from StageActions so existing implementations keep compiling.
type ApprovalActions interface {
	ApprovalSnapshot(ctx context.Context, stageID string) (control.ApprovalSnapshot, error)
	ApproveExpected(ctx context.Context, req control.ApproveExpectedRequest) (control.ApproveExpectedResult, error)
}

// SecondaryActions are optional as a group.
type SecondaryActions interface {
	RetryHook(stageID string) error
	SkipHook(stageID string) error
}

// AttachRequest holds only client-chosen fields: depth, parent task and command/args/env/cwd are never taken from the body.
type AttachRequest struct {
	RequestID   string
	ProfileID   string
	Title       string
	Instruction string
	Mode        string
	Trigger     string
}

// AssistantActions is kept apart from StageActions: most stages never use it.
type AssistantActions interface {
	Attach(ctx context.Context, stageID string, req AttachRequest) (string, error)
	PauseTask(ctx context.Context, taskID string) error
	ContinueTask(ctx context.Context, taskID string) error
	CancelTask(ctx context.Context, taskID string) error
	// The actor is stamped by the adapter, never taken from the body: a model cannot waive its own gate.
	WaiveTask(ctx context.Context, taskID string, reason string) error
}

// Mutations serialize under flowPauseMu and require paused; ListNotes is lock-free.
type FlowActions interface {
	PauseFlow(ctx context.Context) ([]string, error)
	InjectNotesAndResume(ctx context.Context, targetStageID string) error
	CancelNotesAndResume(ctx context.Context) error
	AddNote(root, path string, line *int, text, contentSHA string, expectedRev int) (state.ReviewNote, int, error)
	UpdateNote(id, text string, expectedRev int) (int, error)
	DeleteNote(id string, expectedRev int) (int, error)
	ListNotes() (state.ReviewNotes, error)
}
