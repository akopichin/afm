package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm/contracts/gitcmd"
	"github.com/akopichin/afm/contracts/transportenv"
)

// Drops GIT_* (a git hook starting afm would redirect git) and transport secrets (repository hooks would get them).
func gitIn(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = transportenv.Strip(gitcmd.SanitizeEnv(os.Environ()))
	return cmd
}

// Commit commits only changes under dir, leaving files staged elsewhere untouched.
func Commit(dir, message string) (committed bool, err error) {
	addCmd := gitIn(dir, "add", ".")
	if err := addCmd.Run(); err != nil {
		return false, err
	}

	diffCmd := gitIn(dir, "diff", "--cached", "--quiet", "--", ".")
	err = diffCmd.Run()

	if err == nil {
		return false, nil
	}

	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 1 {
		return false, err
	}

	commitCmd := gitIn(dir, "commit", "-m", message, "--", ".")
	if err := commitCmd.Run(); err != nil {
		return false, err
	}

	return true, nil
}

// CommitPaths commits only the given paths and returns the SHA; empty input or no diff is a no-op.
func CommitPaths(dir, message string, paths []string) (committed bool, sha string, err error) {
	paths = dedupeCleanPaths(paths)
	if len(paths) == 0 {
		return false, "", nil
	}

	addArgs := append([]string{"add", "--"}, paths...)
	if out, err := gitIn(dir, addArgs...).CombinedOutput(); err != nil {
		return false, "", fmt.Errorf("git add: %w: %s", err, out)
	}

	diffArgs := append([]string{"diff", "--cached", "--quiet", "--"}, paths...)
	diffErr := gitIn(dir, diffArgs...).Run()
	if diffErr == nil {
		return false, "", nil
	}
	var exitErr *exec.ExitError
	if !errors.As(diffErr, &exitErr) || exitErr.ExitCode() != 1 {
		// Exit codes other than 1 are real errors, never "has diff".
		return false, "", fmt.Errorf("git diff: %w", diffErr)
	}

	commitArgs := append([]string{"commit", "-m", message, "--"}, paths...)
	if out, err := gitIn(dir, commitArgs...).CombinedOutput(); err != nil {
		return false, "", fmt.Errorf("git commit: %w: %s", err, out)
	}

	shaOut, err := gitIn(dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return true, "", fmt.Errorf("commit created but rev-parse HEAD failed: %w", err)
	}
	return true, strings.TrimSpace(string(shaOut)), nil
}

// dedupeCleanPaths cleans paths and drops empties and duplicates, keeping order.
func dedupeCleanPaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		c := filepath.Clean(p)
		if seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
