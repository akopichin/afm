package gitcmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GitDirRunner runs git with --git-dir: ok reports a zero exit, err an infrastructure failure.
type GitDirRunner func(ctx context.Context, gitDir string, args ...string) (stdout []byte, ok bool, err error)

// RunGitDir is the default GitDirRunner: sanitized environment, no pager, bounded by DefaultTimeout.
func RunGitDir(ctx context.Context, gitDir string, args ...string) ([]byte, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", append([]string{"--no-pager", "--git-dir=" + gitDir}, args...)...)
	cmd.Env = SanitizeEnv(os.Environ())
	out := &cappedWriter{cap: maxOutputBytes}
	cmd.Stdout = out
	runErr := cmd.Run()
	if runErr == nil {
		return out.buf.Bytes(), true, nil
	}
	if cerr := cctx.Err(); cerr != nil {
		return nil, false, cerr
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return nil, false, nil
	}
	return nil, false, runErr
}

// DiffBaseRef returns the diff base: for a linked worktree the branch's fork point, otherwise or on failure "HEAD".
// A non-empty root must contain the common git directory: the dashboard never reads a repository outside it.
func DiffBaseRef(ctx context.Context, run GitDirRunner, gitDir, root string) string {
	const head = "HEAD"
	common, ok, err := run(ctx, gitDir, "rev-parse", "--git-common-dir")
	if err != nil || !ok {
		return head
	}
	commonDir := strings.TrimSpace(string(common))
	if commonDir == "" {
		return head
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(gitDir, commonDir)
	}
	canonCommon, err := filepath.EvalSymlinks(commonDir)
	if err != nil {
		return head
	}
	canonGit, err := filepath.EvalSymlinks(gitDir)
	if err != nil {
		return head
	}
	if canonCommon == canonGit {
		return head
	}
	if root != "" && !within(root, canonCommon) {
		return head
	}
	mainHead, ok, err := run(ctx, canonCommon, "rev-parse", "HEAD")
	if err != nil || !ok {
		return head
	}
	mainRef := strings.TrimSpace(string(mainHead))
	if mainRef == "" {
		return head
	}
	base, ok, err := run(ctx, gitDir, "merge-base", head, mainRef)
	if err != nil || !ok {
		return head
	}
	if ref, _, _ := strings.Cut(strings.TrimSpace(string(base)), "\n"); ref != "" {
		return ref // several bases are possible in criss-cross history, the first is enough
	}
	return head
}

func within(root, p string) bool {
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	return p == canonRoot || strings.HasPrefix(p, canonRoot+string(filepath.Separator))
}
