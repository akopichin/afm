package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/akopichin/afm/contracts/gitcmd"
	"github.com/aymanbagabas/go-udiff"
)

// Truncated at a line boundary, with Truncated=true.
const maxDiffBytes = 4 << 20

// git reads one blob from the local store; anything slower means a wedged repo.
const gitTimeout = 3 * time.Second

const (
	statusModified = "modified"
	statusAdded    = "added"
	statusClean    = "clean"
)

// Baseline is HEAD, or the fork point inside a linked worktree.
func (fs *fsImpl) Diff(ctx context.Context, rootID, relPath string) (Diff, error) {
	rh, clean, err := fs.resolve(rootID, relPath)
	if err != nil {
		return Diff{}, err
	}

	// A file without a verified in-root repo cannot be diffed, binary or not.
	gitDir, repoRel, ok := findGitDir(rh, clean)
	if !ok {
		return Diff{}, ErrDiffUnavailable
	}

	// The fork point keeps work already committed on the worktree branch visible.
	baseRef := diffBaselineRef(ctx, gitDir, rh.root.Path)

	cur, rerr := fs.Read(ctx, rootID, relPath)
	if errors.Is(rerr, ErrBinary) {
		tracked, gerr := gitTracked(ctx, gitDir, baseRef, repoRel)
		if gerr != nil {
			return Diff{}, ErrReadFailed
		}
		status := statusAdded
		if tracked {
			status = statusModified
		}
		return Diff{Path: clean, Baseline: baseRef, Status: status, Binary: true}, nil
	}
	if rerr != nil {
		return Diff{}, rerr
	}

	baseline, tracked, oversize, gerr := gitBaseline(ctx, gitDir, baseRef, repoRel)
	if gerr != nil {
		return Diff{}, ErrReadFailed
	}
	if oversize {
		// Buffering an oversized baseline risks OOM.
		return Diff{Path: clean, Baseline: baseRef, Status: statusModified, Truncated: true}, nil
	}

	status := statusModified
	switch {
	case !tracked:
		status = statusAdded
	case baseline == cur.Content:
		return Diff{Path: clean, Baseline: baseRef, Status: statusClean}, nil
	default:
	}

	body := udiff.Unified(baseRef+":"+repoRel, repoRel, baseline, cur.Content)
	truncated := false
	if len(body) > maxDiffBytes {
		body = truncateOnLine(body, maxDiffBytes)
		truncated = true
	}
	return Diff{Path: clean, Baseline: baseRef, Status: status, Diff: body, Truncated: truncated}, nil
}

// The common git directory must lie within the browse root.
func diffBaselineRef(ctx context.Context, gitDir, rootAbs string) string {
	return gitcmd.DiffBaseRef(ctx, runGit, gitDir, rootAbs)
}

// Looks up `.git` through the secure fd at each level.
func findGitDir(rh *rootHandle, clean string) (gitDir, repoRel string, ok bool) {
	rootPath := filepath.Clean(rh.root.Path)
	relDir := "."
	if clean != "." {
		relDir = path.Dir(clean)
	}
	for {
		relGit := hiddenGitDir
		if relDir != "." {
			relGit = relDir + "/" + hiddenGitDir
		}
		isDir, isRegular, content, err := rh.gitEntry(relGit)
		if err == nil {
			absDir := rootPath
			if relDir != "." {
				absDir = filepath.Join(rootPath, filepath.FromSlash(relDir))
			}
			gd, contained := gitDirFromEntry(rootPath, absDir, isDir, isRegular, content)
			if !contained {
				return "", "", false // external or unusable: refuse, don't fall through
			}
			return gd, repoRelPath(relDir, clean), true
		}
		if errors.Is(err, ErrSymlink) {
			// A symlink `.git` is an escape attempt: refuse, never diff against an outer repo.
			return "", "", false
		}
		if relDir == "." {
			return "", "", false
		}
		relDir = path.Dir(relDir)
	}
}

// The resolved git dir must reside within rootPath.
func gitDirFromEntry(rootPath, absDir string, isDir, isRegular bool, content []byte) (string, bool) {
	if isDir {
		return filepath.Join(absDir, hiddenGitDir), true
	}
	if !isRegular {
		return "", false
	}
	target, ok := parseGitfile(string(content))
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(absDir, target)
	}
	return verifyContained(rootPath, target)
}

// The target of a worktree/submodule gitfile's `gitdir: <path>` line.
func parseGitfile(s string) (string, bool) {
	for _, line := range strings.Split(s, "\n") {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), "gitdir:"); found {
			if p := strings.TrimSpace(rest); p != "" {
				return p, true
			}
		}
	}
	return "", false
}

// Resolves symlinks in both paths; the git dir must be the root or beneath it.
func verifyContained(rootPath, gitDir string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(gitDir)
	if err != nil {
		return "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", false
	}
	if resolved == resolvedRoot || strings.HasPrefix(resolved, resolvedRoot+string(filepath.Separator)) {
		return resolved, true
	}
	return "", false
}

func repoRelPath(relDir, clean string) string {
	if relDir == "." {
		return clean
	}
	return strings.TrimPrefix(clean, relDir+"/")
}

// Explicit --git-dir so git never re-discovers or re-follows `.git`.
func gitBaseline(ctx context.Context, gitDir, baseRef, repoRel string) (content string, tracked, oversize bool, err error) {
	out, ok, err := runGit(ctx, gitDir, "cat-file", "-s", baseRef+":"+repoRel)
	if err != nil {
		return "", false, false, err
	}
	if !ok {
		return "", false, false, nil
	}
	size, perr := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if perr != nil {
		return "", false, false, nil // unexpected output is treated as untracked
	}
	if size > maxContentBytes {
		return "", true, true, nil
	}
	blob, ok, err := runGit(ctx, gitDir, "cat-file", "blob", baseRef+":"+repoRel)
	if err != nil {
		return "", false, false, err
	}
	if !ok {
		return "", false, false, nil
	}
	return string(blob), true, false, nil
}

// For binary files, without reading the blob.
func gitTracked(ctx context.Context, gitDir, baseRef, repoRel string) (bool, error) {
	_, ok, err := runGit(ctx, gitDir, "cat-file", "-e", baseRef+":"+repoRel)
	if err != nil {
		return false, err
	}
	return ok, nil
}

// err only when git could not run or the context ended; a non-zero exit is in code.
func runGitExit(ctx context.Context, gitDir string, args ...string) (out []byte, code int, err error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	full := append([]string{"--git-dir=" + gitDir}, args...)
	cmd := exec.CommandContext(cctx, "git", full...)
	cmd.Env = gitcmd.SanitizeEnv(os.Environ())
	out, err = cmd.Output()
	if err == nil {
		return out, 0, nil
	}
	if cerr := cctx.Err(); cerr != nil {
		return nil, -1, cerr // infra failure
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, exitErr.ExitCode(), nil
	}
	return nil, -1, err // infra failure
}

// ok=false on any non-zero exit, err only on infra failure. Use runGitExit to tell exit codes apart.
func runGit(ctx context.Context, gitDir string, args ...string) (out []byte, ok bool, err error) {
	out, code, err := runGitExit(ctx, gitDir, args...)
	if err != nil {
		return nil, false, err
	}
	return out, code == 0, nil
}

// limit is a byte offset; a line is never split.
func truncateOnLine(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := strings.LastIndexByte(s[:limit], '\n')
	if cut < 0 {
		return ""
	}
	return s[:cut+1]
}
