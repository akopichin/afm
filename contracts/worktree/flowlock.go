package worktree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/progress"
)

// FlowLock serializes a flow's run against a destructive worktree clear.
// Keyed by worktree name, not run directory: a run can restart into a new directory, so a list of them goes stale.
type FlowLock struct {
	l *progress.Lock
}

// ErrFlowLockBusy: another process already holds name's lock.
var ErrFlowLockBusy = errors.New("worktree: flow lock busy")

func flowLockPath(locksDir, name string) string {
	return filepath.Join(locksDir, name+".worktree.lock")
}

// TryLockFlow locks name's worktree without blocking.
func TryLockFlow(locksDir, name string) (*FlowLock, error) {
	if err := os.MkdirAll(locksDir, 0o755); err != nil {
		return nil, fmt.Errorf("worktree: create lock dir %s: %w", locksDir, err)
	}
	l, err := progress.NewLock(flowLockPath(locksDir, name))
	if err != nil {
		return nil, err
	}
	if err := l.TryLock(); err != nil {
		if errors.Is(err, progress.ErrLockBusy) {
			return nil, ErrFlowLockBusy
		}
		return nil, err
	}
	return &FlowLock{l: l}, nil
}

// Close releases the lock; safe on a nil *FlowLock.
func (l *FlowLock) Close() error {
	if l == nil {
		return nil
	}
	l.l.Unlock()
	return nil
}
