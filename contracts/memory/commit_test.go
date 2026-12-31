package memory

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/internal/testenv"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}} {
		testenv.Git(t, repo, args...)
	}
	return repo
}

func TestCommit_AddsAndCommitsOnlyOnChange(t *testing.T) {
	repo := initTestRepo(t)
	memDir := filepath.Join(repo, "m")
	os.MkdirAll(memDir, 0755)
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# Project rules\n"), 0644); err != nil {
		t.Fatal(err)
	}

	committed, err := Commit(memDir, "chore(memory): update project memory")
	if err != nil || !committed {
		t.Fatalf("first commit: committed=%v err=%v", committed, err)
	}
	committed, err = Commit(memDir, "chore(memory): update project memory")
	if err != nil || committed {
		t.Fatalf("second commit should be no-op: committed=%v err=%v", committed, err)
	}
}

func TestCommit_DoesNotSweepUnrelatedStagedFiles(t *testing.T) {
	// Commit(dir) must not sweep unrelated staged files into the memory commit.
	repo := initTestRepo(t)

	memDir := filepath.Join(repo, "m")
	os.MkdirAll(memDir, 0755)
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# Project rules\n"), 0644); err != nil {
		t.Fatal(err)
	}

	unrelatedPath := filepath.Join(repo, "other.txt")
	if err := os.WriteFile(unrelatedPath, []byte("unrelated content\n"), 0644); err != nil {
		t.Fatal(err)
	}

	testenv.Git(t, repo, "add", ".")

	committed, err := Commit(memDir, "chore(memory): initial memory")
	if err != nil || !committed {
		t.Fatalf("first commit: committed=%v err=%v", committed, err)
	}

	stagedFiles := testenv.Git(t, repo, "diff", "--cached", "--name-only")
	if !strings.Contains(stagedFiles, "other.txt") {
		t.Errorf("other.txt should still be staged, but git status shows: %q", stagedFiles)
	}
	if strings.Contains(stagedFiles, "m/memory.md") {
		t.Errorf("m/memory.md should NOT be staged (already committed), but git status shows: %q", stagedFiles)
	}

	if testenv.Git(t, repo, "log", "--oneline", "-1", "--") == "" {
		t.Error("expected at least one commit in log")
	}
}

func TestCommitPaths_CommitsOnlyGivenPaths(t *testing.T) {
	repo := initTestRepo(t)

	wanted := filepath.Join(repo, "m", "memory.md")
	unrelated := filepath.Join(repo, "other.txt")
	if err := os.MkdirAll(filepath.Dir(wanted), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wanted, []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unrelated, []byte("unrelated\n"), 0644); err != nil {
		t.Fatal(err)
	}

	committed, sha, err := CommitPaths(repo, "chore(memory): test", []string{wanted})
	if err != nil {
		t.Fatalf("CommitPaths: %v", err)
	}
	if !committed {
		t.Fatal("expected committed=true")
	}
	if sha == "" {
		t.Fatal("expected non-empty sha")
	}

	status := testenv.Git(t, repo, "status", "--porcelain")
	if strings.Contains(status, "memory.md") {
		t.Errorf("memory.md should be committed, but still shows in status: %q", status)
	}
	if !strings.Contains(status, "other.txt") {
		t.Errorf("other.txt should remain untracked, but is missing from status: %q", status)
	}

	if head := testenv.Git(t, repo, "rev-parse", "HEAD"); head != sha {
		t.Errorf("sha=%q does not match HEAD=%q", sha, head)
	}
}

func TestCommitPaths_NothingToCommit(t *testing.T) {
	repo := initTestRepo(t)
	file := filepath.Join(repo, "m", "memory.md")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CommitPaths(repo, "chore(memory): initial", []string{file}); err != nil {
		t.Fatalf("initial CommitPaths: %v", err)
	}

	committed, sha, err := CommitPaths(repo, "chore(memory): no-op", []string{file})
	if err != nil {
		t.Fatalf("CommitPaths: %v", err)
	}
	if committed || sha != "" {
		t.Fatalf("expected no-op commit, got committed=%v sha=%q", committed, sha)
	}
}

func TestCommitPaths_EmptyPaths(t *testing.T) {
	repo := initTestRepo(t)
	committed, sha, err := CommitPaths(repo, "chore(memory): nothing", nil)
	if err != nil || committed || sha != "" {
		t.Fatalf("want (false,\"\",nil) for empty paths, got (%v,%q,%v)", committed, sha, err)
	}
}

func TestCommitPaths_DedupesPaths(t *testing.T) {
	repo := initTestRepo(t)
	file := filepath.Join(repo, "m", "memory.md")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// A duplicate pathspec must not make git fail.
	committed, _, err := CommitPaths(repo, "chore(memory): dedupe", []string{file, file, filepath.Dir(file) + "/./memory.md"})
	if err != nil {
		t.Fatalf("CommitPaths: %v", err)
	}
	if !committed {
		t.Fatal("expected committed=true")
	}
}

func TestCommitPaths_DiffLaunchErrorPropagates(t *testing.T) {
	nonRepo := t.TempDir()
	file := filepath.Join(nonRepo, "memory.md")
	if err := os.WriteFile(file, []byte("x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, _, err := CommitPaths(nonRepo, "chore(memory): fail", []string{file})
	if err == nil {
		t.Fatal("expected an error for a non-git directory")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		t.Fatalf("launch/128 error must not be mistaken for exit-1 diff: %v", err)
	}
}

func writeMemoryFile(t *testing.T, repo string) string {
	t.Helper()
	memDir := filepath.Join(repo, "m")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# Project rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return memDir
}

var commitFuncs = map[string]func(dir string) (bool, error){
	"Commit": func(dir string) (bool, error) { return Commit(dir, "memory") },
	"CommitPaths": func(dir string) (bool, error) {
		committed, _, err := CommitPaths(dir, "memory", []string{"memory.md"})
		return committed, err
	},
}

// A git hook or `rebase --exec` that starts afm exports the caller's GIT_DIR and GIT_INDEX_FILE.
func TestCommit_IgnoresTheCallersGitEnvironment(t *testing.T) {
	for name, commit := range commitFuncs {
		t.Run(name, func(t *testing.T) {
			caller := initTestRepo(t)
			repo := initTestRepo(t)
			memDir := writeMemoryFile(t, repo)
			t.Setenv("GIT_DIR", filepath.Join(caller, ".git"))
			t.Setenv("GIT_INDEX_FILE", filepath.Join(caller, ".git", "index"))
			t.Setenv("GIT_WORK_TREE", caller)

			committed, err := commit(memDir)
			if err != nil || !committed {
				t.Fatalf("commit: committed=%v err=%v", committed, err)
			}

			if log := testenv.Git(t, repo, "log", "--format=%s"); log != "memory" {
				t.Errorf("the memory commit is not in its own repository: %q", log)
			}
			if out, err := testenv.GitCommand(caller, "rev-parse", "--verify", "-q", "HEAD").CombinedOutput(); err == nil {
				t.Errorf("the caller's repository got a commit: %s", out)
			}
		})
	}
}

// Inside afm's Docker re-exec the hooks would otherwise see the transport secrets.
func TestCommit_HooksDoNotSeeTransportSecrets(t *testing.T) {
	for name, commit := range commitFuncs {
		t.Run(name, func(t *testing.T) {
			repo := initTestRepo(t)
			memDir := writeMemoryFile(t, repo)
			seen := filepath.Join(t.TempDir(), "env.txt")
			hook := "#!/bin/sh\nenv > " + seen + "\n"
			if err := os.WriteFile(filepath.Join(repo, ".git", "hooks", "pre-commit"), []byte(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AFM_SECRET_CLAUDE", "token")
			t.Setenv("AFM_SYSPROMPT_CLAUDE", "prompt")

			if committed, err := commit(memDir); err != nil || !committed {
				t.Fatalf("commit: committed=%v err=%v", committed, err)
			}

			env, err := os.ReadFile(seen)
			if err != nil {
				t.Fatalf("the pre-commit hook did not run: %v", err)
			}
			if strings.Contains(string(env), "AFM_SECRET_") || strings.Contains(string(env), "AFM_SYSPROMPT_") {
				t.Errorf("the hook saw the transport variables:\n%s", env)
			}
		})
	}
}
