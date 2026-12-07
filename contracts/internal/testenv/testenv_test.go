package testenv

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realHome is HOME before Isolate; the probes are variables Isolate must remove.
var realHome = os.Getenv("HOME")

func TestMain(m *testing.M) {
	_ = os.Setenv("AFM_TESTENV_PROBE", "1")
	_ = os.Setenv("GIT_DIR", "/nonexistent")
	cleanup := Isolate()
	defer cleanup()
	m.Run()
}

func TestIsolate_ClearsAmbientVariables(t *testing.T) {
	allowed := map[string]bool{"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_NOSYSTEM": true, "GIT_CEILING_DIRECTORIES": true}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "AFM_") || strings.HasPrefix(name, "GIT_") && !allowed[name] {
			t.Errorf("%s survived Isolate", name)
		}
	}
	for name, want := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CEILING_DIRECTORIES": os.TempDir()} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if home := os.Getenv("HOME"); home == realHome || !strings.HasPrefix(home, os.TempDir()) {
		t.Errorf("HOME = %q, want a fresh directory under %s", home, os.TempDir())
	}
}

func TestIsolate_StubsExternalTools(t *testing.T) {
	for _, name := range stubbedTools {
		out, err := exec.Command(name, "--version").CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != StubExitCode {
			t.Errorf("%s: err = %v, want exit code %d", name, err, StubExitCode)
		}
		if want := "real " + name + " must not run in tests"; !strings.Contains(string(out), want) {
			t.Errorf("%s: output %q, want %q", name, out, want)
		}
	}
}

// The helper must not trust the process environment: a hook's GIT_DIR would redirect it to another repository.
func TestGit_IgnoresAmbientGitVariables(t *testing.T) {
	other := t.TempDir()
	Git(t, other, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))

	repo := t.TempDir()
	Git(t, repo, "init", "-q")
	Git(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	if got := Git(t, repo, "log", "--format=%s"); got != "a" {
		t.Fatalf("log of the test repository = %q, want the commit made in it", got)
	}
	if out, err := GitCommand(other, "rev-parse", "--verify", "HEAD").CombinedOutput(); err == nil {
		t.Fatalf("the ambient repository got a commit: %s", out)
	}
}

// The packages whose tests start git.
var processStartingPackages = []string{"worktree", "memory", "gitcmd"}

func TestProcessStartingPackagesAreIsolated(t *testing.T) {
	for _, pkg := range processStartingPackages {
		files, err := filepath.Glob(filepath.Join("..", "..", pkg, "*_test.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no test files (%v)", pkg, err)
		}
		isolated := false
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			isolated = isolated || strings.Contains(string(src), "func TestMain(") && strings.Contains(string(src), "testenv.Isolate()")
		}
		if !isolated {
			t.Errorf("%s: its TestMain must call testenv.Isolate", pkg)
		}
	}
}

// A temp root inside a repository (TMPDIR in a checkout) must not make a test directory part of that repository.
func TestGitCommand_StopsAtTempRoot(t *testing.T) {
	repo := t.TempDir()
	Git(t, repo, "init", "-q")
	tmp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	dir, err := os.MkdirTemp("", "inside-")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := GitCommand(dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		t.Fatalf("git found the enclosing repository %s from %s", out, dir)
	}
}
