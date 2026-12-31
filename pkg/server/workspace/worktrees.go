package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// Named so goconst does not flag its reuse.
const parentDir = ".."

// Head is enough for merge-base and diff: detached worktrees work and there is no name-to-commit race.
type linkedWorktree struct {
	RelDir string // slash path from the root, e.g. ".worktrees/myflow"
	Head   string
}

// Only worktrees strictly beneath rootAbs, after EvalSymlinks. -z is needed: plain --porcelain C-quotes unusual paths.
// err only on git/exec failure; truncated means the git output overflowed its byte cap.
func enumerateLinkedWorktrees(ctx context.Context, gitDir, workTree, rootAbs string) (res []linkedWorktree, truncated bool, err error) {
	out, overflow, gerr := runGitChanges(ctx, gitDir, workTree, "worktree", "list", "--porcelain", "-z")
	if gerr != nil {
		return nil, false, gerr
	}
	evalRoot, serr := filepath.EvalSymlinks(rootAbs)
	if serr != nil {
		return nil, overflow, nil // not a git error
	}

	var curPath, curHead string
	flush := func() {
		defer func() { curPath, curHead = "", "" }()
		if curPath == "" || curHead == "" {
			return
		}
		if rel, ok := relUnderRoot(evalRoot, curPath); ok {
			res = append(res, linkedWorktree{RelDir: rel, Head: curHead})
		}
	}
	// An empty field separates worktree records.
	for _, f := range splitZ(out) {
		field := string(f)
		switch {
		case field == "":
			flush()
		case strings.HasPrefix(field, "worktree "):
			curPath = strings.TrimPrefix(field, "worktree ")
		case strings.HasPrefix(field, "HEAD "):
			curHead = strings.TrimPrefix(field, "HEAD ")
		default:
		}
	}
	flush() // the final separator may have been dropped as the trailing empty field
	return res, overflow, nil
}

func (fs *fsImpl) HasWorktrees(ctx context.Context, rootID string) bool {
	rh, _, err := fs.resolve(rootID, ".")
	if err != nil {
		return false
	}
	gitDir, _, ok := findGitDir(rh, ".")
	if !ok {
		return false
	}
	// A git error degrades to "no worktrees": this is only a button-visibility probe.
	wts, _, err := enumerateLinkedWorktrees(ctx, gitDir, rh.root.Path, rh.root.Path)
	return err == nil && len(wts) > 0
}

// merge-base may print several bases.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// Shared baseline of the per-file diff and the "vs base" list, so they cannot drift.
// "" with nil err means no common ancestor; err only on git/exec failure.
func forkPoint(ctx context.Context, gitDir, topicRef, mainRef string) (ref string, err error) {
	// merge-base: 1 is no common ancestor, 128 a real failure; runGit would flatten them.
	out, code, gerr := runGitExit(ctx, gitDir, "merge-base", topicRef, mainRef)
	if gerr != nil {
		return "", gerr
	}
	switch code {
	case 0:
		return firstLine(string(out)), nil // criss-cross history may have several; the first is enough
	case 1:
		return "", nil
	default:
		return "", fmt.Errorf("git merge-base exited %d", code)
	}
}

// Checked on symlink-resolved paths; never the root itself.
func relUnderRoot(evalRoot, wtPath string) (string, bool) {
	evalWT, err := filepath.EvalSymlinks(wtPath)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(evalRoot, evalWT)
	if err != nil {
		return "", false
	}
	if rel == "." || rel == parentDir || strings.HasPrefix(rel, parentDir+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
