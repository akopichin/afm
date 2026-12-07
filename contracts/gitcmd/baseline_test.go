package gitcmd_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/contracts/gitcmd"
	"github.com/akopichin/afm/contracts/internal/testenv"
)

func commitFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testenv.Git(t, dir, "add", ".")
	testenv.Git(t, dir, "commit", "-q", "-m", name)
}

func gitDirOf(t *testing.T, dir string) string {
	t.Helper()
	return testenv.Git(t, dir, "rev-parse", "--path-format=absolute", "--git-dir")
}

func TestDiffBaseRef(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	testenv.Git(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "a.txt")
	forkPoint := testenv.Git(t, repo, "rev-parse", "HEAD")

	wt := filepath.Join(repo, ".worktrees", "feature")
	testenv.Git(t, repo, "worktree", "add", "-q", "-b", "feature", wt)
	commitFile(t, wt, "b.txt")
	commitFile(t, repo, "c.txt") // main moves on after the fork

	t.Run("ordinary repository: HEAD", func(t *testing.T) {
		if got := gitcmd.DiffBaseRef(ctx, gitcmd.RunGitDir, gitDirOf(t, repo), ""); got != "HEAD" {
			t.Fatalf("base = %q, want HEAD", got)
		}
	})
	t.Run("linked worktree: the fork point", func(t *testing.T) {
		if got := gitcmd.DiffBaseRef(ctx, gitcmd.RunGitDir, gitDirOf(t, wt), ""); got != forkPoint {
			t.Fatalf("base = %q, want the fork point %s", got, forkPoint)
		}
		if got := gitcmd.DiffBaseRef(ctx, gitcmd.RunGitDir, gitDirOf(t, wt), repo); got != forkPoint {
			t.Fatalf("base within the browse root = %q, want the fork point %s", got, forkPoint)
		}
	})
	t.Run("ordinary repository through a symlink: still HEAD", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(repo, link); err != nil {
			t.Fatal(err)
		}
		if got := gitcmd.DiffBaseRef(ctx, gitcmd.RunGitDir, filepath.Join(link, ".git"), ""); got != "HEAD" {
			t.Fatalf("base = %q, want HEAD: a symlinked path is not a linked worktree", got)
		}
	})
	t.Run("common git dir outside the root: HEAD", func(t *testing.T) {
		if got := gitcmd.DiffBaseRef(ctx, gitcmd.RunGitDir, gitDirOf(t, wt), wt); got != "HEAD" {
			t.Fatalf("base = %q, want HEAD when the main repository is outside the root", got)
		}
	})
}
