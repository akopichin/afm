package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm/contracts/gitcmd"
)

const excludeEntry = ".worktrees/"

// EnsureExcluded adds ".worktrees/" to info/exclude, which is local, so the user's .gitignore is not touched.
func EnsureExcluded(ctx context.Context, base string) error {
	gitDir, err := gitCommonDir(ctx, base)
	if err != nil {
		return err
	}

	infoDir := filepath.Join(gitDir, "info")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		return fmt.Errorf("worktree: create %s: %w", infoDir, err)
	}

	excludePath := filepath.Join(infoDir, "exclude")
	existing, err := os.ReadFile(excludePath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("worktree: read %s: %w", excludePath, err)
	}

	if alreadyExcluded(existing) {
		return nil
	}

	var buf bytes.Buffer
	buf.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteString(excludeEntry)
	buf.WriteByte('\n')

	if err := os.WriteFile(excludePath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("worktree: write %s: %w", excludePath, err)
	}
	return nil
}

// alreadyExcluded accepts ".worktrees/" or ".worktrees", trimmed.
func alreadyExcluded(content []byte) bool {
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == excludeEntry || trimmed == strings.TrimSuffix(excludeEntry, "/") {
			return true
		}
	}
	return false
}

// --git-common-dir is right even inside a linked worktree; gitcmd keeps ambient GIT_DIR from redirecting it.
func gitCommonDir(ctx context.Context, base string) (string, error) {
	out, ok, err := gitcmd.Run(ctx, base, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("worktree: git rev-parse --git-common-dir: %w", err)
	}
	if !ok {
		return "", errors.New("worktree: git rev-parse --git-common-dir failed")
	}
	dir := strings.TrimSpace(out)
	if dir == "" {
		return "", errors.New("worktree: git rev-parse --git-common-dir returned empty output")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	return dir, nil
}
