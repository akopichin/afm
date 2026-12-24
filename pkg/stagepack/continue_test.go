package stagepack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/pipeline"
)

// startRun resolves the flow the way a new run does and records it in a run directory, as afm run does.
func (p project) startRun(path string) (string, Resolved) {
	p.t.Helper()
	_, r := p.load(path)
	runDir := p.t.TempDir()
	if err := Record(runDir, r, nil); err != nil {
		p.t.Fatal(err)
	}
	return runDir, r
}

// continueRun expands the flow for a start that continues the run in runDir, and parses it.
func (p project) continueRun(path, runDir string) (*flow.Flow, Resolved, error) {
	p.t.Helper()
	r, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		return nil, r, err
	}
	f, err := Parse(r)
	return f, r, err
}

func (p project) changes(r Resolved) []Change {
	return Changes(context.Background(), r, p.cache, "")
}

// wantChanges requires exactly one change per listed stage, each mentioning its text.
func wantChanges(t *testing.T, got []Change, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("changes %+v, want one for each of %v", got, want)
	}
	for _, c := range got {
		text, ok := want[c.StageID]
		if !ok || !strings.Contains(c.Text, text) {
			t.Errorf("change %+v, want stage %q mentioning %q", c, c.StageID, text)
		}
	}
}

const reviewV2Params = `params:
  reviewer_command: {default: review-astra}
  max_failures: {type: int, default: 3}
  extra: {}
`

// writeReviewV2 turns the review pack at dir into version 2.0.0, which declares a required parameter extra.
func writeReviewV2(t *testing.T, dir string) {
	t.Helper()
	manifest := strings.Replace(fmt.Sprintf(reviewManifest, "2.0.0"), "params:\n  reviewer_command: {default: review-astra}\n  max_failures: {type: int, default: 3}\n", reviewV2Params, 1)
	writeFile(t, dir, ManifestFile, manifest)
	writeFile(t, dir, "scripts/gate.sh", "#!/bin/sh\nexit 2\n")
}

func gateRun(t *testing.T, f *flow.Flow) string {
	t.Helper()
	return stageByID(t, f, "review").Verify.Steps[0].Run
}

// A continued run takes its pack stage from the run's record: the recorded snapshot, the recorded with and the
// recorded overrides. A with naming a parameter only the new version has is not applied to the old snapshot.
func TestContinueTakesThePackStageFromTheRecord(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	writeReviewV2(t, filepath.Join(p.root, "packs", "review"))
	p.flow("alpha.yaml", strings.Replace(alphaFlow, "max_failures: 2\n", "max_failures: 5\n      extra: x\n    interactive: true\n", 1))

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	review := stageByID(t, f, "review")
	if !strings.HasPrefix(gateRun(t, f), "bash "+start.Packs[0].Snapshot.Dir) || review.Verify.MaxFailures == nil || *review.Verify.MaxFailures != 2 || review.Interactive {
		t.Fatalf("review = %+v, want the recorded snapshot, max_failures 2 and no interactive override", review)
	}
	if r.Packs[0].Version != "1.0.0" || r.Packs[0].Snapshot != start.Packs[0].Snapshot {
		t.Errorf("packs %+v, want the recorded %+v", r.Packs, start.Packs)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "its use in the flow file changed"})
}

// The same with a Git pack whose new ref brings a version with a parameter the recorded one lacks.
func TestContinueKeepsTheRecordedRefOfAGitPack(t *testing.T) {
	g := newGitPacks(t)
	v2 := g.tagV2(t)
	p := newProject(t)
	use := "{git: '" + g.url + "', ref: %s, path: packs/review}"
	flowText := "name: g\nstages:\n  - use: " + use + "\n    id: review\n    with: {reviewer_command: review-astra%s}\n"
	path := p.flow("g.yaml", fmt.Sprintf(flowText, "v1", ""))
	runDir, start := p.startRun(path)
	p.flow("g.yaml", fmt.Sprintf(flowText, "v2", ", extra: x"))

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	if r.Packs[0].Commit != g.first || r.Packs[0].Snapshot != start.Packs[0].Snapshot {
		t.Errorf("packs %+v, want commit %s", r.Packs, g.first)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "its use in the flow file changed"})
	if _, err := p.resolve(path); err != nil {
		t.Errorf("a new run takes v2 (%s) with its parameter: %v", v2, err)
	}
}

// A ref YAML reads as the same number as the recorded one is still another tag: the use changed, even when both tags
// name one commit, so that the source alone looks the same.
func TestContinueReportsARefThatReadsAsTheRecordedNumber(t *testing.T) {
	g := newGitPacks(t)
	g.tag(t, "1.1", g.first)
	g.tag(t, "1.10", g.first)
	p := newProject(t)
	flowText := "name: g\nstages:\n  - use: {git: '" + g.url + "', ref: %s, path: packs/review}\n    id: review\n"
	path := p.flow("g.yaml", fmt.Sprintf(flowText, "1.1"))
	runDir, _ := p.startRun(path)
	p.flow("g.yaml", fmt.Sprintf(flowText, "1.10"))

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "its use in the flow file changed"})
}

// tag tags commit in the pack repository.
func (g *gitPacks) tag(t *testing.T, name, commit string) {
	t.Helper()
	testenv.Git(t, g.work, "tag", "-a", "-m", name, name, commit)
	testenv.Git(t, g.work, "push", "--quiet", g.bare, "refs/tags/"+name)
}

// tagV2 commits version 2.0.0 of the review pack, which declares a required parameter extra, tags it v2 and returns
// the commit.
func (g *gitPacks) tagV2(t *testing.T) string {
	t.Helper()
	writeFile(t, filepath.Join(g.work, "packs", "review"), ManifestFile,
		strings.Replace(fmt.Sprintf(packManifest, "2.0.0"), "params:\n  reviewer_command: {default: review-astra}\n", "params:\n  reviewer_command: {default: review-astra}\n  extra: {}\n", 1))
	testenv.Git(t, g.work, "commit", "--quiet", "-am", "v2")
	testenv.Git(t, g.work, "tag", "-a", "-m", "v2", "v2")
	testenv.Git(t, g.work, "push", "--quiet", "--tags", g.bare, "main")
	return testenv.Git(t, g.work, "rev-parse", "HEAD")
}

// A pack folder edited after the run started does not reach it; the edit is reported once.
func TestContinueAfterThePackFolderChanged(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	writeFile(t, filepath.Join(p.root, "packs", "review"), "scripts/gate.sh", "#!/bin/sh\nexit 1\n")

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gateRun(t, f), "bash "+start.Packs[0].Snapshot.Dir) {
		t.Errorf("gate step %q, want the recorded snapshot %s", gateRun(t, f), start.Packs[0].Snapshot.Dir)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "now has other content"})
}

// A tag moved after the run started: the run keeps the recorded commit, and the move is reported once.
func TestContinueAfterTheTagMoved(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	runDir, start := p.startRun(path)
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1 moved", "v1", g.second)
	testenv.Git(t, g.work, "push", "--quiet", "--force", g.bare, "v1")

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Packs[0].Commit != g.first || r.Packs[0].Snapshot != start.Packs[0].Snapshot {
		t.Errorf("packs %+v, want the recorded commit %s", r.Packs, g.first)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": g.second[:12]})
}

// removeSnapshot deletes a published, read-only snapshot.
func removeSnapshot(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tree, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = fs.WalkDir(tree.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = tree.Chmod(rel, 0o755)
		}
		return nil
	})
	_ = tree.Close()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

// A missing snapshot of a Git pack is rebuilt from the recorded commit in the cache, without the network.
func TestContinueRestoresAGitSnapshotOffline(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	runDir, start := p.startRun(path)
	removeSnapshot(t, start.Packs[0].Snapshot.Dir)
	if err := os.RemoveAll(g.bare); err != nil {
		t.Fatal(err)
	}

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue offline: %v", err)
	}
	if r.Packs[0].Snapshot != start.Packs[0].Snapshot {
		t.Errorf("snapshot %+v, want %+v rebuilt", r.Packs[0].Snapshot, start.Packs[0].Snapshot)
	}
	if _, err := os.Stat(start.Packs[0].Snapshot.Dir); err != nil {
		t.Errorf("the snapshot was not rebuilt: %v", err)
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("an unreachable source reports nothing, got %+v", changes)
	}
}

// A commit the cache lacks is fetched by the commit itself, not by the moved ref; without the repository the error
// names what to do.
func TestContinueRestoresAGitSnapshotByItsCommit(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	runDir, start := p.startRun(path)
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1 moved", "v1", g.second)
	testenv.Git(t, g.work, "push", "--quiet", "--force", g.bare, "v1")
	removeSnapshot(t, start.Packs[0].Snapshot.Dir)
	other := project{t: t, root: p.root, cache: newCache(t)}

	_, r, err := other.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue with an empty cache: %v", err)
	}
	if r.Packs[0].Commit != g.first || r.Packs[0].Snapshot.SHA256 != start.Packs[0].Snapshot.SHA256 {
		t.Errorf("packs %+v, want commit %s", r.Packs, g.first)
	}

	if err := os.RemoveAll(g.bare); err != nil {
		t.Fatal(err)
	}
	_, _, err = project{t: t, root: p.root, cache: newCache(t)}.continueRun(path, runDir)
	wantErr(t, err, "stage pack review 1.0.0", "snapshot", "is missing", g.first[:12], "--worktree-clear")
	if !errors.Is(err, ErrSnapshotMissing) {
		t.Errorf("error %v is not ErrSnapshotMissing, which afm run completes with the command to run again", err)
	}
}

// A missing snapshot of a local pack is rebuilt from the folder when it still has the recorded content; otherwise
// the error says how to get it back.
func TestContinueRestoresALocalSnapshotOnlyFromTheSameContent(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	removeSnapshot(t, start.Packs[0].Snapshot.Dir)
	if _, _, err := p.continueRun(path, runDir); err != nil {
		t.Fatalf("an unchanged folder restores the snapshot: %v", err)
	}

	removeSnapshot(t, start.Packs[0].Snapshot.Dir)
	writeFile(t, filepath.Join(p.root, "packs", "review"), "scripts/gate.sh", "#!/bin/sh\nexit 1\n")
	_, _, err := p.continueRun(path, runDir)
	wantErr(t, err, "stage pack review 1.0.0", "is missing", "the pack folder now has other content", "--worktree-clear")
}

// Links to other stages and the budget are the flow's: the engine reads them from the flow file when a run continues.
// Placeholders in the budget take the recorded parameters, and none of this counts as a change of the pack stage.
func TestContinueTakesLinksAndBudgetFromTheFlow(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	edited := strings.Replace(alphaFlow, "id: implement", "id: build", 1)
	edited = strings.Replace(edited, "depends_on: [implement]", "depends_on: [build]\n    budget:\n      tokens: ${params.max_failures}", 1)
	p.flow("alpha.yaml", edited)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	review := stageByID(t, f, "review")
	if !slices.Equal(review.DependsOn, []string{"build"}) || review.Budget == nil || review.Budget.Tokens != 2 {
		t.Fatalf("review deps %v budget %+v, want [build] and 2 tokens", review.DependsOn, review.Budget)
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("links and budget are not pack changes: %+v", changes)
	}
}

// A pack stage removed from the flow stays in the run, which still needs its pack's recipes; a new stage on a
// recorded pack is expanded on the recorded snapshot. Both are reported.
func TestContinueReportsRemovedAndAddedStages(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	p.flow("alpha.yaml", strings.Replace(alphaFlow, "id: review", "id: review2", 1))

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "no longer in the flow file", "review2": "not part of this run"})

	p.flow("alpha.yaml", "name: alpha\nstages:\n  - id: implement\n    name: Implement\n    agents: [auto]\n")
	_, r, err = p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := MergeConfig(config.Config{}, r).Docker.Agents["review-opus"]; !ok {
		t.Errorf("the recorded pack's recipes are gone with its use: %+v", MergeConfig(config.Config{}, r).Docker.Agents)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "no longer in the flow file"})
}

// A source the continued run did not use is refused with what to do instead.
func TestContinueRefusesANewPack(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	writeReviewPack(t, filepath.Join(p.root, "other", "review"), "1.0.0")
	p.flow("alpha.yaml", alphaFlow+"  - use: ../other/review\n    id: second\n")

	_, _, err := p.continueRun(path, runDir)
	wantErr(t, err, `stage "second"`, "did not use this pack", "--worktree-clear")
}

// A run that recorded no packs continues the way a new run resolves.
func TestContinueOfARunWithoutPacksResolvesAsNew(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	_, fresh := p.load(path)
	_, r, err := p.continueRun(path, t.TempDir())
	if err != nil || r.Packs[0].Snapshot != fresh.Packs[0].Snapshot || p.changes(r) != nil {
		t.Fatalf("packs %+v (%v), want a fresh resolution", r.Packs, err)
	}
}

// A continued run keeps what it recorded: Record writes nothing into it and refuses any other run, and a fresh
// expansion is not recorded over a run that holds a record.
func TestRecordKeepsTheProvenanceOfAContinuedRun(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	before, err := os.ReadFile(filepath.Join(runDir, ProvenanceFile))
	if err != nil {
		t.Fatal(err)
	}
	p.flow("alpha.yaml", strings.Replace(alphaFlow, "max_failures: 2", "max_failures: 4", 1))
	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}

	if err := Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(runDir, ProvenanceFile)); string(after) != string(before) {
		t.Errorf("the record changed:\n%s\nwas\n%s", after, before)
	}
	wantErr(t, Record(t.TempDir(), r, nil), "expected to continue run "+filepath.Base(runDir))
	_, fresh := p.load(path)
	wantErr(t, Record(runDir, fresh, nil), "run "+filepath.Base(runDir), "recorded its stage packs")
}

// The record holds what a continued run needs: the packs with their sources and snapshots, and every pack stage as
// the flow wrote it.
func TestRecordWritesTheProvenance(t *testing.T) {
	p := newProject(t)
	runDir, start := p.startRun(p.flow("alpha.yaml", alphaFlow))
	data, err := os.ReadFile(filepath.Join(runDir, ProvenanceFile))
	if err != nil {
		t.Fatal(err)
	}
	var rec provenance
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Version != 1 || len(rec.Packs) != 1 || rec.Packs[0].Snapshot != start.Packs[0].Snapshot || rec.Packs[0].Source.Kind != pipeline.SourceLocal {
		t.Errorf("record %s", data)
	}
	if len(rec.Stages) != 1 || rec.Stages[0].ID != "review" || rec.Stages[0].SiteID != "review" || !strings.Contains(rec.Stages[0].Site, "reviewer_command: review-opus") {
		t.Errorf("stages %+v", rec.Stages)
	}
}

// An unknown record version, or a record whose stage names a pack it lacks, is refused rather than read wrongly.
func TestContinueRefusesAnUnknownRecordVersion(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	writeFile(t, runDir, ProvenanceFile, `{"version": 2, "packs": []}`)
	_, _, err := p.continueRun(path, runDir)
	wantErr(t, err, ProvenanceFile, "version 2")

	writeFile(t, runDir, ProvenanceFile, `{"version": 1, "packs": [], "stages": [{"id": "review", "source": {"kind": "local", "location": "/x"}}]}`)
	_, _, err = p.continueRun(path, runDir)
	wantErr(t, err, ProvenanceFile, `stage "review" names a pack the record does not hold`)
}

// Expanding the flow again within a continued run, as the budget export does, takes the recorded stages too.
func TestResolveAgainContinuesLikeTheStart(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	writeReviewV2(t, filepath.Join(p.root, "packs", "review"))
	edited := strings.Replace(alphaFlow, "max_failures: 2\n", "max_failures: 2\n      extra: x\n    budget: {tokens: 7}\n", 1)
	p.flow("alpha.yaml", edited)
	_, start, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}

	r, err := ResolveAgain(path, []byte(edited), start)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(r)
	if err != nil {
		t.Fatal(err)
	}
	if b := stageByID(t, f, "review").Budget; b == nil || b.Tokens != 7 {
		t.Errorf("budget %+v, want the flow's 7 tokens", b)
	}
}

// Each change becomes one notice of its stage after the notices the run already has, in the form the dashboard replays,
// and only in the run afm continues: a start that the engine gave another run writes nothing anywhere.
func TestRecordWritesTheChangesIntoTheContinuedRunOnly(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, runDir, "notices.jsonl", `{"type":"other"}`+"\n")
	changes := []Change{{StageID: "review", Text: "changed"}, {StageID: "docs", Text: "gone"}}

	other := t.TempDir()
	wantErr(t, Record(other, r, changes), "expected to continue run "+filepath.Base(runDir))
	if _, err := os.Stat(filepath.Join(other, "notices.jsonl")); err == nil {
		t.Error("the run afm did not continue got the notices")
	}
	if err := Record(runDir, r, changes); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(runDir, "notices.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 || lines[0] != `{"type":"other"}` {
		t.Fatalf("notices %q", lines)
	}
	var n struct {
		Type    string            `json:"type"`
		StageID string            `json:"stage_id"`
		Data    map[string]string `json:"data"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &n); err != nil || n.Type != NoticeChanged || n.StageID != "review" || n.Data["message"] != "changed" {
		t.Fatalf("notice %s (%v)", lines[1], err)
	}
}

// Stages of one id template are told apart by their expanded ids, a parameter left out taking the pack's default, not
// another stage's value: moved around, each keeps its recorded definition and budget, and nothing is reported.
func TestContinueMatchesStagesOfOneIDTemplateByTheirIDs(t *testing.T) {
	p := newProject(t)
	site := func(with string, tokens int) string {
		return fmt.Sprintf("  - use: ../packs/review\n    id: check-${params.max_failures}-${params.reviewer_command}\n    with: {%s}\n    budget:\n      tokens: %d\n", with, tokens)
	}
	both, byMaxDefault, byCommandDefault := site("max_failures: 2, reviewer_command: x", 100), site("reviewer_command: x", 200), site("max_failures: 2", 300)
	path := p.flow("twins.yaml", "name: twins\nstages:\n"+both+byMaxDefault+byCommandDefault)
	runDir, _ := p.startRun(path)
	p.flow("twins.yaml", "name: twins\nstages:\n"+byCommandDefault+byMaxDefault+both)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct{ tokens, maxFailures int }{"check-2-x": {100, 2}, "check-3-x": {200, 3}, "check-2-review-astra": {300, 2}} {
		s := stageByID(t, f, id)
		if s.Budget == nil || s.Budget.Tokens != uint64(want.tokens) || s.Verify.MaxFailures == nil || *s.Verify.MaxFailures != want.maxFailures {
			t.Errorf("stage %s: budget %+v, max_failures %v; want %+v", id, s.Budget, s.Verify.MaxFailures, want)
		}
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("a stage that only moved is not a change: %+v", changes)
	}
}

// A stage is matched by the id it expands to only on the pack its use named: a stage of another pack whose id template
// gives the same id on the recorded pack's defaults does not take that stage's record.
func TestContinueMatchesByIDOnlyOnThePackTheStageUses(t *testing.T) {
	p := newProject(t)
	for _, name := range []string{"lint", "test"} {
		writeStagePack(t, filepath.Join(p.root, "packs", name), name, "  mode: {default: "+name+"}\n",
			"  name: Check\n  script: sh ${pack.dir}/scripts/gate.sh ${params.mode}\n")
	}
	lint := "  - use: ../packs/lint\n    id: check-lint\n    with: {mode: strict}\n    budget: {tokens: 100}\n"
	test := "  - use: ../packs/test\n    id: check-${params.mode}\n    budget: {tokens: 200}\n"
	path := p.flow("checks.yaml", "name: checks\nstages:\n"+lint+test)
	runDir, _ := p.startRun(path)
	p.flow("checks.yaml", "name: checks\nstages:\n"+test+lint)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue the swapped stages: %v", err)
	}
	for id, want := range map[string]struct {
		tokens int
		script string
	}{"check-lint": {100, "gate.sh strict"}, "check-test": {200, "gate.sh test"}} {
		s := stageByID(t, f, id)
		if s.Budget == nil || s.Budget.Tokens != uint64(want.tokens) || !strings.HasSuffix(s.Script, want.script) {
			t.Errorf("stage %s: budget %+v, script %q; want %+v", id, s.Budget, s.Script, want)
		}
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("stages that only moved are not a change: %+v", changes)
	}
}

// Parameters given through aliases build the id as in the first expansion: stages of one id template keep their
// records and budgets when they swap places.
func TestContinueMatchesStagesWhoseParametersAreAliases(t *testing.T) {
	p := newProject(t)
	site := func(alias string, tokens int) string {
		return fmt.Sprintf("  - use: ../packs/review\n    id: check-${params.max_failures}\n    with: {max_failures: *%s}\n    budget: {tokens: %d}\n", alias, tokens)
	}
	head := "name: aliased\nmax_parallel: &one 1\nstages:\n  - id: base\n    name: Base\n    agents: [auto]\n    max_parallel: &two 2\n"
	path := p.flow("aliased.yaml", head+site("one", 100)+site("two", 200))
	runDir, _ := p.startRun(path)
	p.flow("aliased.yaml", head+site("two", 200)+site("one", 100))

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"check-1": 1, "check-2": 2} {
		s := stageByID(t, f, id)
		if s.Budget == nil || s.Budget.Tokens != uint64(want*100) || s.Verify.MaxFailures == nil || *s.Verify.MaxFailures != want {
			t.Errorf("stage %s: budget %+v, max_failures %v; want %d00 tokens and %d", id, s.Budget, s.Verify.MaxFailures, want, want)
		}
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("stages that only moved are not a change: %+v", changes)
	}
}

// A flow that names a pack stage's id through an anchor continues unchanged: the anchors the flow writes stay.
func TestContinueKeepsTheAnchorsOfTheFlow(t *testing.T) {
	p := newProject(t)
	path := p.flow("anchored.yaml", "name: anchored\nstages:\n  - use: ../packs/review\n    id: &review review\n"+
		"  - id: after\n    name: After\n    agents: [auto]\n    depends_on: [*review]\n")
	runDir, _ := p.startRun(path)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue an unchanged flow: %v", err)
	}
	if deps := stageByID(t, f, "after").DependsOn; !slices.Equal(deps, []string{"review"}) {
		t.Errorf("after depends on %v, want [review]", deps)
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("unchanged flow: %+v", changes)
	}
}

// The flow file started from another directory continues on the recorded pack, not the one its relative use names
// from where the file is now; the check for changes looks at that one, the pack a new run would take.
func TestContinueFindsTheRecordedPackOfAMovedFlow(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	moved := filepath.Join(t.TempDir(), "flows")
	writeFile(t, moved, "alpha.yaml", alphaFlow)
	besideMoved := filepath.Join(moved, "..", "packs", "review")
	writeReviewPack(t, besideMoved, "1.0.0")

	f, r, err := p.continueRun(filepath.Join(moved, "alpha.yaml"), runDir)
	if err != nil {
		t.Fatalf("continue a moved flow: %v", err)
	}
	if r.Packs[0].Snapshot != start.Packs[0].Snapshot || !strings.HasPrefix(gateRun(t, f), "bash "+start.Packs[0].Snapshot.Dir) {
		t.Errorf("packs %+v, want the recorded %+v", r.Packs, start.Packs)
	}
	if changes := p.changes(r); len(changes) != 0 {
		t.Errorf("the same pack beside the moved flow is no change: %+v", changes)
	}
	writeReviewV2(t, besideMoved)
	wantChanges(t, p.changes(r), map[string]string{"review": "its source now has other content: version 2.0.0"})
}

// A continued run keeps the snapshot directory its stages were frozen with under another cache; when it is gone and
// the snapshot is rebuilt elsewhere, the run is refused before a stage starts, naming the directory to restore.
func TestContinueKeepsTheRecordedSnapshotDirectory(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	other := project{t: t, root: p.root, cache: newCache(t)}

	_, r, err := other.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Packs[0].Snapshot.Dir != start.Packs[0].Snapshot.Dir {
		t.Errorf("snapshot %s, want the recorded %s", r.Packs[0].Snapshot.Dir, start.Packs[0].Snapshot.Dir)
	}
	if err := Record(runDir, r, nil); err != nil {
		t.Errorf("record the continued run: %v", err)
	}

	removeSnapshot(t, start.Packs[0].Snapshot.Dir)
	_, r, err = other.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("the unchanged folder rebuilds the snapshot: %v", err)
	}
	err = Record(runDir, r, nil)
	wantErr(t, err, "stage pack review 1.0.0", start.Packs[0].Snapshot.Dir, "--worktree-clear")
	if !errors.Is(err, ErrSnapshotMissing) {
		t.Errorf("error %v is not ErrSnapshotMissing", err)
	}
}

// A source that turned into something that no longer loads is a change; a source that cannot be reached is not.
func TestChangesReportsASourceThatNoLongerLoads(t *testing.T) {
	t.Run("moved tag", func(t *testing.T) {
		g := newGitPacks(t)
		p := newProject(t)
		path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
		runDir, _ := p.startRun(path)
		testenv.Git(t, g.work, "rm", "--quiet", "packs/review/"+ManifestFile)
		testenv.Git(t, g.work, "commit", "--quiet", "-m", "no manifest")
		broken := testenv.Git(t, g.work, "rev-parse", "HEAD")
		testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1 moved", "v1")
		testenv.Git(t, g.work, "push", "--quiet", "--force", g.bare, "v1")

		_, r, err := p.continueRun(path, runDir)
		if err != nil {
			t.Fatal(err)
		}
		wantChanges(t, p.changes(r), map[string]string{"review": "commit " + broken[:12] + ", which does not load"})
	})
	t.Run("local resource removed", func(t *testing.T) {
		p := newProject(t)
		path := p.flow("alpha.yaml", alphaFlow)
		runDir, _ := p.startRun(path)
		if err := os.RemoveAll(filepath.Join(p.root, "packs", "review", "scripts")); err != nil {
			t.Fatal(err)
		}
		_, r, err := p.continueRun(path, runDir)
		if err != nil {
			t.Fatal(err)
		}
		wantChanges(t, p.changes(r), map[string]string{"review": "no longer loads"})
	})
	t.Run("local folder unreachable", func(t *testing.T) {
		p := newProject(t)
		path := p.flow("alpha.yaml", alphaFlow)
		runDir, _ := p.startRun(path)
		if err := os.RemoveAll(filepath.Join(p.root, "packs")); err != nil {
			t.Fatal(err)
		}
		_, r, err := p.continueRun(path, runDir)
		if err != nil {
			t.Fatal(err)
		}
		if changes := p.changes(r); len(changes) != 0 {
			t.Errorf("a folder that is not there is not reported: %+v", changes)
		}
	})
}

// A Git pack pinned by an earlier run of the same pipeline commit takes the recorded commit, not the ref's new one.
func TestResolveTakesThePinnedCommitOfAGitPack(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	_, start := p.load(path)
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1 moved", "v1", g.second)
	testenv.Git(t, g.work, "push", "--quiet", "--force", g.bare, "v1")

	r, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Pinned: start.Packs})
	if err != nil {
		t.Fatal(err)
	}
	if r.Packs[0].Commit != g.first || r.Packs[0].Source.Ref != "v1" || r.Packs[0].Snapshot != start.Packs[0].Snapshot {
		t.Errorf("packs %+v, want ref v1 pinned to %s", r.Packs, g.first)
	}
	if fresh, err := p.resolve(path); err != nil || fresh.Packs[0].Commit != g.second {
		t.Errorf("without the pin the ref resolves again: %+v, %v", fresh.Packs, err)
	}
}

// A pipeline run stopped before it recorded its stage packs continues on those its binding pinned: a moved tag is a
// change, and Record writes the record into that run only.
func TestContinueOnTheBindingOfARunWithoutARecord(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	_, start := p.load(path)
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1 moved", "v1", g.second)
	testenv.Git(t, g.work, "push", "--quiet", "--force", g.bare, "v1")
	runDir := t.TempDir()

	r, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Pinned: start.Packs, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		t.Fatal(err)
	}
	if r.Packs[0].Commit != g.first {
		t.Errorf("packs %+v, want the pinned commit %s", r.Packs, g.first)
	}
	changes := p.changes(r)
	wantChanges(t, changes, map[string]string{"review": "commit " + g.second[:12]})
	other := t.TempDir()
	wantErr(t, Record(other, r, changes), "expected to continue run "+filepath.Base(runDir))
	if _, err := os.Stat(filepath.Join(other, ProvenanceFile)); err == nil {
		t.Error("the run afm did not continue got a record")
	}
	if err := Record(runDir, r, changes); err != nil {
		t.Fatal(err)
	}
	if _, again, err := p.continueRun(path, runDir); err != nil || again.Packs[0].Commit != g.first {
		t.Errorf("the next start continues on %+v (%v), want the recorded commit %s", again.Packs, err, g.first)
	}
}

// A pipeline's run reads its local packs from the pipeline's snapshot, which never changes; the check for changes
// looks at the pipeline's source instead, where the user edits the flow and the packs.
func TestChangesOfAPipelineLookAtItsSource(t *testing.T) {
	p := newProject(t)
	source, snapshot := filepath.Join(p.root, "pipe"), filepath.Join(p.root, "snapshot")
	const pipeFlow = "name: pipe\nstages:\n  - use: ./packs/review\n    id: review\n    with: {max_failures: 1}\n"
	for _, dir := range []string{source, snapshot} {
		writeReviewPack(t, filepath.Join(dir, "packs", "review"), "1.0.0")
		writeFile(t, dir, "flow.yaml", pipeFlow)
	}
	flowPath := filepath.Join(snapshot, "flow.yaml")
	start, err := Resolve(context.Background(), flowPath, Options{CacheRoot: p.cache, Within: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	if err := Record(runDir, start, nil); err != nil {
		t.Fatal(err)
	}
	r, err := Resolve(context.Background(), flowPath, Options{CacheRoot: p.cache, Within: snapshot, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(source, "packs", "review"), "scripts/gate.sh", "#!/bin/sh\nexit 1\n")
	wantChanges(t, Changes(context.Background(), r, p.cache, source), map[string]string{"review": "now has other content"})
	writeFile(t, source, "flow.yaml", strings.Replace(pipeFlow, "max_failures: 1", "max_failures: 2", 1))
	wantChanges(t, Changes(context.Background(), r, p.cache, source), map[string]string{"review": "its use in the flow file changed"})
	writeFile(t, source, "flow.yaml", "stages: being edited\n")
	wantChanges(t, Changes(context.Background(), r, p.cache, source), nil)
	if changes := Changes(context.Background(), r, p.cache, ""); len(changes) != 0 {
		t.Errorf("the snapshot itself never changes: %+v", changes)
	}
}

// Stages that come through a merge key are not compared with the record: nothing is said about the recorded one.
func TestChangesSayNothingAboutMergedStages(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	p.flow("alpha.yaml", "name: alpha\ncommon: &common\n  stages:\n    - {id: other, agents: [auto]}\n<<: *common\n")
	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), nil)
}
