// Package testenv keeps a test binary away from the developer's tools, home directory and git repository.
// contracts/internal/testenv is its twin for the contracts module, which cannot import this one.
package testenv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	// Resolved before HOME moves: its defaults would point nested go commands at an empty module cache.
	goEnv := goEnvironment(root)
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
	setEnv := func(vars ...string) {
		for _, kv := range vars {
			name, value, _ := strings.Cut(kv, "=")
			if err := os.Setenv(name, value); err != nil {
				panic(err)
			}
		}
	}
	// Temp files stay inside root, which is also the ceiling for git's search for a repository. The go caches
	// are shared: tests here build the afm binary, and a cold build cache would recompile it for every run.
	setEnv("HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"TMPDIR="+root, "TMP="+root, "TEMP="+root,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setEnv(append(gitIsolation(), goEnv...)...)
	return func() { _ = os.RemoveAll(root) }
}

// gitIsolation keeps git off the developer's config and out of any repository enclosing the temp root, which
// holds the isolated HOME as well.
func gitIsolation() []string {
	return []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES=" + os.TempDir()}
}

// goEnvironment pins the go settings that HOME decides by default: both caches and the go env file. Go writes
// telemetry under the user's home, so its directory moves into root for this call; GOENV keeps the original.
func goEnvironment(root string) []string {
	cmd := exec.Command(GoTool(), "env", "-json", "GOMODCACHE", "GOCACHE", "GOENV")
	cmd.Env = append(os.Environ(), "TEST_TELEMETRY_DIR="+filepath.Join(root, "go-telemetry"))
	if os.Getenv("GOENV") == "" {
		if configDir, err := os.UserConfigDir(); err == nil {
			cmd.Env = append(cmd.Env, "GOENV="+filepath.Join(configDir, "go", "env"))
		}
	}
	out, err := cmd.Output()
	if err != nil {
		panic(fmt.Errorf("go env: %w", err))
	}
	var values map[string]string
	if err := json.Unmarshal(out, &values); err != nil {
		panic(fmt.Errorf("go env: %w", err))
	}
	var env []string
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	return env
}

// GoTool is the go command of the toolchain that built the test, never a go found on PATH. runtime.GOROOT is
// deprecated only for binaries copied to another machine; a test binary runs where it was built.
func GoTool() string {
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

// ListDeps returns `go list -deps` of the patterns, resolved from the test's working directory.
func ListDeps(t testing.TB, patterns ...string) []string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command(GoTool(), append([]string{"list", "-deps"}, patterns...)...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %v: %v\n%s", patterns, err, stderr.Bytes())
	}
	return strings.Fields(string(out))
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
