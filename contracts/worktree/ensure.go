package worktree

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/akopichin/afm/contracts/fsutil"
	"github.com/akopichin/afm/contracts/gitcmd"
)

// ClearMode selects how aggressively Ensure resets an existing worktree.
type ClearMode int

const (
	ClearNone     ClearMode = iota // reuse as is
	ClearWorktree                  // discard uncommitted work, keep branch and commits
	ClearAll                       // delete the branch too, re-create from HEAD
)

// Decided before touching anything, so a clear flag can't destroy a worktree the conflict check should refuse.
type pathState int

const (
	stateAbsent pathState = iota
	stateOurs
	stateConflict
)

// A full checkout or teardown can outlast gitcmd.DefaultTimeout on a large repo.
const checkoutTimeout = 2 * time.Minute

// Ensure creates or reuses a worktree of p.Branch at p.Path; any other state is an error, never silently repaired.
func Ensure(ctx context.Context, p Plan, mode ClearMode) error {
	if _, ok, err := gitcmd.Run(ctx, p.Base, "rev-parse", "--git-common-dir"); err != nil || !ok {
		return fmt.Errorf("worktree: %s is not a git repository", p.Base)
	}

	// Best-effort.
	if _, ok, err := gitcmd.Run(ctx, p.Base, "worktree", "prune"); err != nil || !ok {
		log.Printf("WARN: worktree prune in %s failed (continuing)", p.Base)
	}

	listOut, ok, err := gitcmd.Run(ctx, p.Base, "worktree", "list", "--porcelain")
	if err != nil || !ok {
		return fmt.Errorf("worktree: failed to list worktrees in %s", p.Base)
	}
	entries := ParseList(listOut)

	_, branchExists, err := gitcmd.Run(ctx, p.Base, "rev-parse", "--verify", "--quiet", "refs/heads/"+p.Branch)
	if err != nil {
		return fmt.Errorf("worktree: failed to check branch %q in %s", p.Branch, p.Base)
	}

	cleanPath := canonicalPath(p.Path)

	// Also refuse another entry owning p.Branch, in every mode, before any mutation.
	for _, e := range entries {
		if canonicalPath(e.Path) == cleanPath {
			continue
		}
		if e.Branch == p.Branch {
			return fmt.Errorf("worktree: branch %q is already checked out at %s; rename the flow or remove that worktree", p.Branch, e.Path)
		}
	}

	state, conflictDetail := classify(entries, cleanPath, p.Branch)
	if state == stateConflict {
		return fmt.Errorf("worktree: %s: %s", p.Path, conflictDetail)
	}

	// Clear modes reset only what afm owns.
	if mode != ClearNone {
		done, err := resetForClear(ctx, p, mode, state, branchExists)
		if err != nil {
			return err
		}
		if done {
			return finish(ctx, p)
		}
		branchExists = false
		state = stateAbsent
	}

	switch {
	case state == stateOurs:
		return finish(ctx, p)
	case branchExists:
		return fmt.Errorf("worktree: branch %q exists but is not checked out anywhere; re-attach it by hand (git worktree add %s %s), delete the branch, or re-run with --worktree-clear", p.Branch, p.Path, p.Branch)
	default:
		if err := os.MkdirAll(p.Dir, 0o755); err != nil {
			return fmt.Errorf("worktree: create %s: %w", p.Dir, err)
		}
		if _, ok, err := gitcmd.RunWithTimeout(ctx, checkoutTimeout, p.Base, "worktree", "add", "-b", p.Branch, p.Path); err != nil || !ok {
			return fmt.Errorf("worktree: failed to create worktree %s on branch %q", p.Path, p.Branch)
		}
		return finish(ctx, p)
	}
}

// git раскрывает симлинки (macOS /var): без этого не узнать собственный worktree и получить отказ.
func canonicalPath(p string) string {
	if c, err := fsutil.CanonicalPath(p); err == nil {
		return c
	}
	return filepath.Clean(p)
}

func classify(entries []Entry, cleanPath, branch string) (state pathState, conflictDetail string) {
	for i := range entries {
		e := &entries[i]
		if canonicalPath(e.Path) != cleanPath {
			continue
		}
		if e.Detached {
			return stateConflict, "registered as a detached worktree, not on a branch"
		}
		if e.Branch != branch {
			return stateConflict, fmt.Sprintf("registered on branch %q, not %q", e.Branch, branch)
		}
		return stateOurs, ""
	}

	// A directory git does not know about is a stray afm must never touch.
	if _, err := os.Stat(cleanPath); err == nil {
		return stateConflict, "exists on disk but is not a registered git worktree"
	}

	return stateAbsent, ""
}

// done=false: the caller creates the worktree, with branchExists now false.
func resetForClear(ctx context.Context, p Plan, mode ClearMode, state pathState, branchExists bool) (done bool, err error) {
	switch {
	case state == stateOurs:
		if err := removeWorktree(ctx, p); err != nil {
			return false, err
		}
		if mode == ClearAll {
			if err := deleteBranch(ctx, p); err != nil {
				return false, err
			}
			if _, ok, err := gitcmd.RunWithTimeout(ctx, checkoutTimeout, p.Base, "worktree", "add", "-b", p.Branch, p.Path); err != nil || !ok {
				return false, fmt.Errorf("worktree: failed to re-create worktree %s on branch %q", p.Path, p.Branch)
			}
			return true, nil
		}
		// The branch is kept, so attach without -b.
		if _, ok, err := gitcmd.RunWithTimeout(ctx, checkoutTimeout, p.Base, "worktree", "add", p.Path, p.Branch); err != nil || !ok {
			return false, fmt.Errorf("worktree: failed to re-attach worktree %s to branch %q", p.Path, p.Branch)
		}
		return true, nil

	case state == stateAbsent && branchExists:
		if mode == ClearAll {
			if err := deleteBranch(ctx, p); err != nil {
				return false, err
			}
			return false, nil
		}
		if _, ok, err := gitcmd.RunWithTimeout(ctx, checkoutTimeout, p.Base, "worktree", "add", p.Path, p.Branch); err != nil || !ok {
			return false, fmt.Errorf("worktree: failed to re-attach worktree %s to branch %q", p.Path, p.Branch)
		}
		return true, nil

	default: // absent, no branch: nothing to reset
		return false, nil
	}
}

// afm never force-deletes a directory itself.
func removeWorktree(ctx context.Context, p Plan) error {
	// A locked worktree needs --force twice.
	if _, ok, err := gitcmd.RunWithTimeout(ctx, checkoutTimeout, p.Base, "worktree", "remove", "--force", "--force", p.Path); err != nil || !ok {
		return fmt.Errorf("worktree: failed to remove worktree %s", p.Path)
	}
	if _, statErr := os.Stat(p.Path); statErr == nil {
		return fmt.Errorf("worktree: %s still exists on disk after removal; afm will not force-delete it", p.Path)
	}
	return nil
}

// The branch is already proved to be checked out nowhere else.
func deleteBranch(ctx context.Context, p Plan) error {
	if _, ok, err := gitcmd.Run(ctx, p.Base, "branch", "-D", p.Branch); err != nil || !ok {
		return fmt.Errorf("worktree: failed to delete branch %q", p.Branch)
	}
	return nil
}

// EnsureExcluded failing must never fail Ensure.
func finish(ctx context.Context, p Plan) error {
	if err := EnsureExcluded(ctx, p.Base); err != nil {
		log.Printf("WARN: worktree: EnsureExcluded for %s: %v", p.Base, err)
	}
	return nil
}
