package stagepack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/pipeline"
)

const packManifest = `schema_version: 2
kind: stage
name: review
version: %s
agents: agents.yaml
resources: [scripts, skills]
params:
  reviewer_command: {default: review-astra}
stage:
  name: Independent review
  agents: [auto]
  skills_dir: skills
`

const packAgents = `docker:
  agents:
    review-astra:
      type: codex
      model: gpt-6.2-astra
`

// writePack lays out a review pack at dir with one undeclared file that the snapshot must leave out.
func writePack(t *testing.T, dir, version string) {
	t.Helper()
	writeFile(t, dir, ManifestFile, fmt.Sprintf(packManifest, version))
	writeFile(t, dir, "agents.yaml", packAgents)
	writeFile(t, dir, "scripts/gate.sh", "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(dir, "scripts", "gate.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "skills/review/SKILL.md", "# review\n")
	writeFile(t, dir, "notes.txt", "not declared\n")
}

func loadLocal(t *testing.T, flowDir, use, cache string) (Pack, error) {
	t.Helper()
	src, err := ParseSource(yamlNode(t, use), flowDir)
	if err != nil {
		t.Fatal(err)
	}
	return Load(context.Background(), src, cache, "")
}

func TestLoadLocalPack(t *testing.T) {
	flowDir := t.TempDir()
	writePack(t, filepath.Join(flowDir, "packs", "review"), "1.0.0")
	cache := newCache(t)

	p, err := loadLocal(t, flowDir, "./packs/review", cache)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := filepath.Dir(p.Snapshot.Dir), pipeline.SnapshotsRoot(cache); got != want {
		t.Errorf("snapshot in %s, want under %s", got, want)
	}
	if filepath.Base(p.Snapshot.Dir) != p.Snapshot.SHA256 || p.Commit != "" {
		t.Errorf("snapshot %+v, commit %q", p.Snapshot, p.Commit)
	}
	for _, rel := range []string{ManifestFile, "agents.yaml", "scripts/gate.sh", "skills/review/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(p.Snapshot.Dir, rel)); err != nil {
			t.Errorf("declared %s is missing from the snapshot: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Snapshot.Dir, "notes.txt")); !os.IsNotExist(err) {
		t.Errorf("undeclared notes.txt was copied (stat err %v)", err)
	}
	if info, err := os.Stat(filepath.Join(p.Snapshot.Dir, "scripts", "gate.sh")); err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("gate.sh lost its exec bit: %v %v", info, err)
	}
	if p.Manifest.Name != "review" || p.Manifest.Version != "1.0.0" {
		t.Errorf("manifest %+v", p.Manifest.Manifest)
	}
	if r, ok := p.Layer.Agents["review-astra"]; !ok || r.Model != "gpt-6.2-astra" {
		t.Errorf("pack agents = %+v", p.Layer.Agents)
	}
}

func TestLoadReusesTheSnapshotOfUnchangedContent(t *testing.T) {
	flowDir := t.TempDir()
	pack := filepath.Join(flowDir, "packs", "review")
	writePack(t, pack, "1.0.0")
	cache := newCache(t)

	first, err := loadLocal(t, flowDir, "./packs/review", cache)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, pack, "notes.txt", "an undeclared edit does not change the pack\n")
	second, err := loadLocal(t, flowDir, "./packs/review", cache)
	if err != nil {
		t.Fatal(err)
	}
	if second.Snapshot != first.Snapshot {
		t.Fatalf("same content got a new snapshot: %+v then %+v", first.Snapshot, second.Snapshot)
	}

	writeFile(t, pack, "scripts/gate.sh", "#!/bin/sh\nexit 1\n")
	third, err := loadLocal(t, flowDir, "./packs/review", cache)
	if err != nil {
		t.Fatal(err)
	}
	if third.Snapshot.SHA256 == first.Snapshot.SHA256 {
		t.Fatal("an edited pack kept its old snapshot")
	}
	if data, err := os.ReadFile(filepath.Join(first.Snapshot.Dir, "scripts", "gate.sh")); err != nil || !strings.Contains(string(data), "exit 0") {
		t.Fatalf("the earlier snapshot changed: %q %v", data, err)
	}
}

func TestLoadRejectsASymlinkInThePack(t *testing.T) {
	flowDir := t.TempDir()
	pack := filepath.Join(flowDir, "packs", "review")
	writePack(t, pack, "1.0.0")
	outside := t.TempDir()
	writeFile(t, outside, "secret.sh", "#!/bin/sh\n")
	if err := os.Symlink(filepath.Join(outside, "secret.sh"), filepath.Join(pack, "scripts", "link.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocal(t, flowDir, "./packs/review", newCache(t)); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v, want a symlink rejection", err)
	}
}

func TestLoadRejectsAMissingResource(t *testing.T) {
	flowDir := t.TempDir()
	pack := filepath.Join(flowDir, "packs", "review")
	writePack(t, pack, "1.0.0")
	if err := os.RemoveAll(filepath.Join(pack, "skills")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocal(t, flowDir, "./packs/review", newCache(t)); err == nil || !strings.Contains(err.Error(), "skills") {
		t.Fatalf("err = %v, want the missing skills resource named", err)
	}
}

func TestLoadRejectsAPackCommandWithoutThePackPrefix(t *testing.T) {
	flowDir := t.TempDir()
	pack := filepath.Join(flowDir, "packs", "review")
	writePack(t, pack, "1.0.0")
	writeFile(t, pack, "agents.yaml", strings.Replace(packAgents, "review-astra", "astra", 1))
	if _, err := loadLocal(t, flowDir, "./packs/review", newCache(t)); err == nil || !strings.Contains(err.Error(), `must start with "review-"`) {
		t.Fatalf("err = %v, want the pack prefix rule", err)
	}
}

// gitPacks is a bare repository with the review pack in packs/review: tag v1 on the first commit (version 1.0.0)
// and a second commit on main (version 1.1.0).
type gitPacks struct {
	url, bare, work string
	first, second   string
}

func newGitPacks(t *testing.T) *gitPacks {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	g := &gitPacks{bare: filepath.Join(root, "packs.git"), work: filepath.Join(root, "work")}
	testenv.Git(t, root, "init", "--quiet", "-b", "main", g.work)
	writePack(t, filepath.Join(g.work, "packs", "review"), "1.0.0")
	testenv.Git(t, g.work, "add", ".")
	testenv.Git(t, g.work, "commit", "--quiet", "-m", "first")
	g.first = testenv.Git(t, g.work, "rev-parse", "HEAD")
	testenv.Git(t, g.work, "tag", "-a", "-m", "v1", "v1")
	writeFile(t, filepath.Join(g.work, "packs", "review"), ManifestFile, fmt.Sprintf(packManifest, "1.1.0"))
	testenv.Git(t, g.work, "commit", "--quiet", "-am", "second")
	g.second = testenv.Git(t, g.work, "rev-parse", "HEAD")
	testenv.Git(t, root, "clone", "--quiet", "--bare", g.work, g.bare)
	g.url = "file://" + g.bare
	return g
}

func (g *gitPacks) load(t *testing.T, ref, path, cache, offlineCommit string) (Pack, error) {
	t.Helper()
	src, err := ParseSource(yamlNode(t, "{git: '"+g.url+"', ref: '"+ref+"', path: "+path+"}"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return Load(context.Background(), src, cache, offlineCommit)
}

func TestLoadGitPackPinsTheRefToACommit(t *testing.T) {
	g := newGitPacks(t)
	cache := newCache(t)
	cases := []struct {
		ref, commit, version string
	}{
		{"v1", g.first, "1.0.0"},
		{"main", g.second, "1.1.0"},
		{g.first, g.first, "1.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.ref, func(t *testing.T) {
			p, err := g.load(t, tc.ref, "packs/review", cache, "")
			if err != nil {
				t.Fatal(err)
			}
			if p.Commit != tc.commit || p.Manifest.Version != tc.version {
				t.Fatalf("commit %s version %s, want %s %s", p.Commit, p.Manifest.Version, tc.commit, tc.version)
			}
			if _, err := os.Stat(filepath.Join(p.Snapshot.Dir, "notes.txt")); !os.IsNotExist(err) {
				t.Errorf("undeclared notes.txt was copied (stat err %v)", err)
			}
			if _, ok := p.Layer.Agents["review-astra"]; !ok {
				t.Errorf("pack agents = %+v", p.Layer.Agents)
			}
		})
	}
}

func TestLoadGitPackOfflineByTheRecordedCommit(t *testing.T) {
	g := newGitPacks(t)
	cache := newCache(t)
	online, err := g.load(t, "v1", "packs/review", cache, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(g.bare); err != nil {
		t.Fatal(err)
	}

	offline, err := g.load(t, "v1", "packs/review", cache, online.Commit)
	if err != nil {
		t.Fatalf("offline load by the recorded commit: %v", err)
	}
	if offline.Commit != online.Commit || offline.Snapshot != online.Snapshot {
		t.Fatalf("offline %s %+v, online %s %+v", offline.Commit, offline.Snapshot, online.Commit, online.Snapshot)
	}
	if _, err := g.load(t, "v1", "packs/review", cache, ""); err == nil {
		t.Fatal("an online load succeeded without the repository: the offline case proves nothing")
	}
	if _, err := g.load(t, "v1", "packs/review", cache, g.second); err == nil || !strings.Contains(err.Error(), "not in the local cache") {
		t.Fatalf("err = %v, want an uncached commit refused", err)
	}
}

func TestLoadGitPackWithoutStageManifest(t *testing.T) {
	g := newGitPacks(t)
	if _, err := g.load(t, "v1", "packs", newCache(t), ""); err == nil || !strings.Contains(err.Error(), ManifestFile) || !strings.Contains(err.Error(), g.first) {
		t.Fatalf("err = %v, want the missing %s named with the commit", err, ManifestFile)
	}
}

func TestLoadGitPackRejectsADeclaredSymlink(t *testing.T) {
	g := newGitPacks(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(g.work, "packs", "review", "scripts", "link.sh")); err != nil {
		t.Fatal(err)
	}
	testenv.Git(t, g.work, "add", ".")
	testenv.Git(t, g.work, "commit", "--quiet", "-m", "declared symlink")
	testenv.Git(t, g.work, "push", "--quiet", g.bare, "main")
	if _, err := g.load(t, "main", "packs/review", newCache(t), ""); err == nil || !strings.Contains(err.Error(), "scripts/link.sh") {
		t.Fatalf("err = %v, want a rejection naming scripts/link.sh", err)
	}
}
