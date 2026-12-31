package workspace

import (
	"context"
	"errors"
)

type ChangeMode string

const (
	ChangeModeIndex ChangeMode = "index"
	ChangeModeHead  ChangeMode = "head"
	ChangeModeBase  ChangeMode = "base" // committed work of linked worktree branches
)

type FS interface {
	Roots() []RootView
	// Runs a git subprocess: call it from the roots handler, never the hot path.
	HasWorktrees(ctx context.Context, rootID string) bool
	List(ctx context.Context, rootID, relPath, cursor string) (Page, error)
	Reference(ctx context.Context, rootID, relPath string) (Reference, error)
	Read(ctx context.Context, rootID, relPath string) (File, error)
	Diff(ctx context.Context, rootID, relPath string) (Diff, error)
	Changes(ctx context.Context, rootID string, mode ChangeMode) (ChangeList, error)
	Search(ctx context.Context, rootID, query string) (SearchResult, error)
	Close() error
}

// Mapped to HTTP status codes by the handlers.
var (
	ErrInvalidRootOrPath = errors.New("workspace: invalid root or path")
	ErrNotFound          = errors.New("workspace: not found")
	ErrDiffUnavailable   = errors.New("workspace: diff unavailable")
	ErrTooLarge          = errors.New("workspace: file too large")
	ErrBinary            = errors.New("workspace: binary file")
	ErrSymlink           = errors.New("workspace: symlink not supported")
	ErrReadFailed        = errors.New("workspace: read failed")
)
