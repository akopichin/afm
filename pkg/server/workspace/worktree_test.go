//go:build linux

package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/internal/testenv"
)

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
}

func addWorktree(t *testing.T, root, rel, branch string) {
	t.Helper()
	testenv.Git(t, root, "worktree", "add", filepath.FromSlash(rel), "-b", branch)
}

func TestDiff_InsideLinkedWorktree(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	gitCommitAll(t, root, "init")

	addWorktree(t, root, ".worktrees/myflow", "myflow")
	writeFile(t, root, ".worktrees/myflow/main.go", "package main\n\nfunc main() { println(\"hi\") }\n")

	fs := newFS(t, Root{ID: "project", Path: root, Kind: "project"})
	defer fs.Close()

	d, err := fs.Diff(context.Background(), "project", ".worktrees/myflow/main.go")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if d.Status != statusModified {
		t.Fatalf("status = %q, want %q; diff=%+v", d.Status, statusModified, d)
	}
	if !strings.Contains(d.Diff, `println("hi")`) {
		t.Fatalf("diff body missing the worktree-local edit: %q", d.Diff)
	}
}

// Baseline is the fork point, so committed and uncommitted branch work both show.
func TestDiff_InsideLinkedWorktreeOnDivergedBranch(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	gitCommitAll(t, root, "init") // the fork point

	addWorktree(t, root, ".worktrees/myflow", "myflow")
	wtDir := filepath.Join(root, ".worktrees", "myflow")

	writeFile(t, root, ".worktrees/myflow/main.go", "package main\n\nfunc main() {\n\tprintln(\"marker\")\n}\n")
	gitCommitAll(t, wtDir, "marker on worktree branch")

	writeFile(t, root, ".worktrees/myflow/main.go", "package main\n\nfunc main() {\n\tprintln(\"marker\")\n\tprintln(\"final\")\n}\n")

	fs := newFS(t, Root{ID: "project", Path: root, Kind: "project"})
	defer fs.Close()

	d, err := fs.Diff(context.Background(), "project", ".worktrees/myflow/main.go")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if d.Status != statusModified {
		t.Fatalf("status = %q, want %q; diff=%+v", d.Status, statusModified, d)
	}
	if !strings.Contains(d.Diff, `println("marker")`) {
		t.Fatalf("diff body missing the COMMITTED branch change (baseline should be the fork, not the branch tip): %q", d.Diff)
	}
	if !strings.Contains(d.Diff, `println("final")`) {
		t.Fatalf("diff body missing the uncommitted edit: %q", d.Diff)
	}
	if d.Baseline == "HEAD" || d.Baseline == "" {
		t.Fatalf("baseline must be the worktree fork point, not %q", d.Baseline)
	}
}

// An ambient GIT_COMMON_DIR would override the worktree's commondir redirection.
func TestDiff_IgnoresAmbientGitEnv(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, root, "main.go", "package main\n")
	gitCommitAll(t, root, "init")

	addWorktree(t, root, ".worktrees/myflow", "myflow")
	writeFile(t, root, ".worktrees/myflow/main.go", "package main\n// edit\n")

	t.Setenv("GIT_COMMON_DIR", "/nonexistent")

	fs := newFS(t, Root{ID: "project", Path: root, Kind: "project"})
	defer fs.Close()

	d, err := fs.Diff(context.Background(), "project", ".worktrees/myflow/main.go")
	if err != nil {
		t.Fatalf("Diff under ambient GIT_COMMON_DIR: %v", err)
	}
	if d.Status != statusModified || !strings.Contains(d.Diff, "edit") {
		t.Fatalf("diff wrong under ambient GIT_COMMON_DIR: %+v", d)
	}
}

func TestList_ShowsWorktreeButHidesItsGitFile(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, root, "main.go", "package main\n")
	gitCommitAll(t, root, "init")
	addWorktree(t, root, ".worktrees/myflow", "myflow")

	info, err := os.Lstat(filepath.Join(root, ".worktrees", "myflow", ".git"))
	if err != nil {
		t.Fatalf("lstat worktree .git: %v", err)
	}
	if info.IsDir() {
		t.Fatal("expected the linked worktree's .git to be a file, got a directory")
	}

	fs := newFS(t, Root{ID: "project", Path: root, Kind: "project"})
	defer fs.Close()

	p, err := fs.List(context.Background(), "project", ".worktrees/myflow", "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var sawMainGo, sawGit bool
	for _, e := range p.Entries {
		switch e.Name {
		case "main.go":
			sawMainGo = true
		case ".git":
			sawGit = true
		default:
		}
	}
	if !sawMainGo {
		t.Fatalf("worktree listing missing main.go: %+v", p.Entries)
	}
	if sawGit {
		t.Fatalf("worktree listing must hide its .git file: %+v", p.Entries)
	}
}
