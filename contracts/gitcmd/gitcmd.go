// Package gitcmd runs git subprocesses with a sanitized environment.
package gitcmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultTimeout bounds a single git invocation.
const DefaultTimeout = 10 * time.Second

// Output past this cap is drained and discarded, so a runaway command can't exhaust memory.
const maxOutputBytes = 4 << 20

// SanitizeEnv drops GIT_* variables: an ambient GIT_DIR would silently redirect an explicitly addressed repository.
func SanitizeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// cappedWriter keeps draining past the cap so the child is never blocked on a full pipe.
type cappedWriter struct {
	buf bytes.Buffer
	cap int
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if room := c.cap - c.buf.Len(); room > 0 {
		if len(p) <= room {
			c.buf.Write(p)
		} else {
			c.buf.Write(p[:room])
		}
	}
	return len(p), nil
}

// Run executes git in dir; a non-zero exit is ok=false, err=nil, and err means git could not run or ctx ended.
func Run(ctx context.Context, dir string, args ...string) (stdout string, ok bool, err error) {
	return RunWithTimeout(ctx, DefaultTimeout, dir, args...)
}

// RunWithTimeout is Run for slow file I/O: a kill mid-checkout leaves a half worktree that later looks valid.
func RunWithTimeout(ctx context.Context, timeout time.Duration, dir string, args ...string) (stdout string, ok bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	full := append([]string{"--no-pager", "-C", dir}, args...)
	cmd := exec.CommandContext(cctx, "git", full...)
	cmd.Env = SanitizeEnv(os.Environ())
	out := &cappedWriter{cap: maxOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = nil

	runErr := cmd.Run()
	if runErr == nil {
		return out.buf.String(), true, nil
	}
	if cerr := cctx.Err(); cerr != nil {
		return "", false, cerr
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return "", false, nil
	}
	return "", false, runErr
}
