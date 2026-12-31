package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/worktree"
)

// A constant only so goconst does not flag the reuse.
const parentDir = ".."

// Outside run directories, so the lock survives a restart into a fresh run dir.
func flowLocksDir() string {
	return filepath.Join(runsDir(), ".worktree-locks")
}

// --worktree > flow > env AFM_WORKTREES > config > off. An explicit --worktree even overrides a flow's off.
func worktreesEnabled(worktreeName string, cfg config.Config, f *flow.Flow) bool {
	if worktreeName != "" {
		return true
	}
	if f != nil && f.Worktrees != nil {
		return *f.Worktrees
	}
	return cfg.Worktrees.IsEnabled()
}

// For this run only; the flow file is not touched.
func disableWorktrees(f *flow.Flow) {
	off := false
	f.Worktrees = &off
}

// --worktree sets only the run directory prefix, flow-lock key and branch; f.Name is never changed.
func runNameFor(worktreeName, flowName string) string {
	return cmp.Or(worktreeName, flowName)
}

func clearModeFromFlags(wantClear, clearForce bool) (worktree.ClearMode, error) {
	switch {
	case wantClear && clearForce:
		return worktree.ClearNone, errors.New("--worktree-clear and --worktree-clear-force are mutually exclusive")
	case clearForce:
		return worktree.ClearAll, nil
	case wantClear:
		return worktree.ClearWorktree, nil
	default:
		return worktree.ClearNone, nil
	}
}

// "" and nil lock when the feature is off. A non-nil lock must be held for the run's entire lifetime:
// run directories can change mid-flight, so the lock is per flow, and a clear is followed by a run.
// In the re-exec'd container it is not taken: the host holds it, and a second attempt would deadlock.
func resolveWorktree(ctx context.Context, afmRoot string, f *flow.Flow, cfg config.Config, mode worktree.ClearMode, worktreeName string) (string, *worktree.FlowLock, error) {
	if config.ReExecedIntoContainer() {
		return os.Getenv(docker.WorktreeEnvVar), nil, nil
	}
	if !worktreesEnabled(worktreeName, cfg, f) {
		if mode != worktree.ClearNone {
			return "", nil, errors.New("worktree: --worktree-clear requires worktrees to be enabled (set worktrees: true in flow.yaml, AFM_WORKTREES=1, or worktrees.enabled in config)")
		}
		return "", nil, nil
	}

	base, err := engine.WorktreeBase(afmRoot, f)
	if err != nil {
		return "", nil, err
	}

	// Only afm-root is mounted in Docker: a root_dir outside it would not exist there, so fail fast.
	if cfg.Docker.IsDockerEnabled() {
		absAfmRoot, absErr := filepath.Abs(afmRoot)
		if absErr != nil {
			return "", nil, absErr
		}
		if !engine.IsSubPath(absAfmRoot, base) {
			return "", nil, fmt.Errorf("worktree: root_dir resolves to %q, which is outside the Docker-mounted project directory %q; move root_dir inside the project, or disable Docker", base, absAfmRoot)
		}
	}

	p, err := worktree.PlanFor(base, runNameFor(worktreeName, f.Name))
	if err != nil {
		return "", nil, err
	}

	// Taken before the first mutating git call; keyed by p.Branch, the same name the error below reports.
	runLock, err := worktree.TryLockFlow(flowLocksDir(), p.Branch)
	if err != nil {
		return "", nil, flowLockError(err, p.Branch)
	}
	if err := worktree.Ensure(ctx, p, mode); err != nil {
		runLock.Close() //nolint:errcheck
		return "", nil, err
	}
	return p.Path, runLock, nil
}

// Other errors pass through unwrapped.
func flowLockError(err error, name string) error {
	if errors.Is(err, worktree.ErrFlowLockBusy) {
		return fmt.Errorf("worktree: %q's worktree is in use by another `afm run` or `--worktree-clear`; wait a moment and retry", name)
	}
	return err
}
