// Package testenv keeps a test binary away from the developer's tools, home directory and git repository.
// internal/testenv of the afm module is its twin: neither module can import the other's internal packages.
package testenv

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/gitcmd"
)

// StubExitCode is the exit status of every stubbed tool.
const StubExitCode = 97

// stubbedTools are the programs a test could reach on the developer's PATH: agent CLIs, Docker, a browser.
var stubbedTools = []string{
	"claude", "codex", "codex-as-claude", "cursor-agent", "docker", "gh", "npm", "open", "xdg-open",
	"chrome-devtools-mcp",
}

// Isolate must run in TestMain before m.Run and after any dispatch of child modes that read their own AFM_*
// variables. It returns the cleanup that removes the temporary home.
func Isolate() (cleanup func()) {
	root, err := os.MkdirTemp("", "afm-test-env-")
	if err != nil {
		panic(err)
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "AFM_") {
			if err := os.Unsetenv(name); err != nil {
				panic(err)
			}
		}
	}
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	for _, dir := range []string{home, bin} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			panic(err)
		}
	}
	for _, name := range stubbedTools {
		script := fmt.Sprintf("#!/bin/sh\necho 'real %s must not run in tests' >&2\nexit %d\n", name, StubExitCode)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			panic(err)
		}
	}
	vars := append(gitIsolation(),
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, kv := range vars {
		name, value, _ := strings.Cut(kv, "=")
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	return func() { _ = os.RemoveAll(root) }
}

// gitIsolation keeps git off the developer's config and out of any repository enclosing the temp root.
func gitIsolation() []string {
	return []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES=" + os.TempDir()}
}

// GitCommand prepares git in dir with an environment built from scratch rather than trusted: an ambient GIT_DIR
// or GIT_INDEX_FILE (a git hook exports them) would redirect it to the real repository.
func GitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitcmd.SanitizeEnv(os.Environ()), gitIsolation()...)
	cmd.Env = append(cmd.Env,
		"GIT_AUTHOR_NAME=afm-test", "GIT_AUTHOR_EMAIL=afm-test@example.com",
		"GIT_COMMITTER_NAME=afm-test", "GIT_COMMITTER_EMAIL=afm-test@example.com")
	return cmd
}

// Git runs GitCommand and returns its trimmed stdout, failing t when git fails.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := GitCommand(dir, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, stderr.Bytes())
	}
	return strings.TrimSpace(string(out))
}
