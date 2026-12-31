package stagepack

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
)

func resolveInContainer(path string, handed []byte) (Resolved, error) {
	return Resolve(context.Background(), path, Options{Handed: handed})
}

func TestAHandedOverFlowIsTakenAsTheHostExpandedIt(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	_, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(p.root, "packs")); err != nil {
		t.Fatal(err)
	}
	p.flow("alpha.yaml", strings.Replace(alphaFlow, "reviewer_command: review-opus", "reviewer_command: other", 1))

	r, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := gateRun(t, f); !strings.HasPrefix(got, "bash "+host.Packs[0].Snapshot.Dir) {
		t.Errorf("gate step %q, want the host's snapshot %s", got, host.Packs[0].Snapshot.Dir)
	}
	if step := stageByID(t, f, "review").Verify.Steps[1].Command; step != "review-opus" {
		t.Errorf("review step runs %q, want the host's review-opus", step)
	}
	if string(r.Bytes()) != string(host.Bytes()) || !reflect.DeepEqual(r.Packs, host.Packs) || !reflect.DeepEqual(r.Stages, host.Stages) {
		t.Errorf("taken over %+v %+v, want the host's %+v %+v", r.Packs, r.Stages, host.Packs, host.Stages)
	}
	if got := MergeConfig(config.Config{}, r).Docker.Agents["review-opus"]; got.Model != "opus" {
		t.Errorf("review-opus = %+v, want the pack's recipe", got)
	}
	runDir := t.TempDir()
	if err := Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(runDir, ResolvedFile)); string(data) != string(host.Bytes()) {
		t.Errorf("the run recorded %q, want the host's expanded flow", data)
	}
	if data, _ := os.ReadFile(filepath.Join(runDir, ProvenanceFile)); !strings.Contains(string(data), host.Packs[0].Snapshot.Dir) {
		t.Errorf("the run recorded %s, want the host's snapshot directory", data)
	}
}

// Earlier afm versions did not say the flow is expanded; its stages do.
func TestAHandOverOfAnEarlierVersionIsStillExpanded(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	hostFlow, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	earlier := strings.Replace(string(handed), `,"expanded":true`, "", 1)
	if earlier == string(handed) {
		t.Fatal("the hand-over does not say that the flow is expanded")
	}
	r, err := resolveInContainer(path, []byte(earlier))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustParse(t, r); !reflect.DeepEqual(got, hostFlow) {
		t.Errorf("the container parsed %+v, want the host's %+v", got, hostFlow)
	}
}

func TestAHandedOverFlowWithoutPacksIsTheOneTheHostRead(t *testing.T) {
	p := newProject(t)
	const plain = "name: plain\nstages:\n  - id: a\n    name: A\n    agents: [auto]\n"
	path := p.flow("plain.yaml", plain)
	_, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.flow("plain.yaml", strings.Replace(plain, "id: a", "id: edited", 1))
	r, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	if f := mustParse(t, r); f.Stages[0].ID != "a" || r.HasPacks() || r.ContinuedRun() != "" {
		t.Errorf("the container runs %+v, packs %v, continued run %q; want the flow the host read alone", f.Stages, r.HasPacks(), r.ContinuedRun())
	}
	runDir := t.TempDir()
	if err := Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(runDir); len(entries) != 0 {
		t.Errorf("a plain flow wrote %v", entries)
	}
}

// No source is looked at, and only the host's run gets a record.
func TestAHandedOverContinuationKeepsTheHostsRunAndChanges(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	writeFile(t, filepath.Join(p.root, "packs", "review"), "scripts/gate.sh", "#!/bin/sh\nexit 1\n")
	_, host, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	changes := p.changes(host)
	wantChanges(t, changes, map[string]string{"review": "now has other content"})
	handed, err := HandOver(host, changes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(p.root, "packs")); err != nil {
		t.Fatal(err)
	}

	r, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	if got := Changes(context.Background(), r, p.cache, ""); !reflect.DeepEqual(got, changes) {
		t.Errorf("changes %+v, want the host's %+v", got, changes)
	}
	wantErr(t, Record(t.TempDir(), r, changes), "expected to continue run "+filepath.Base(runDir))
	if err := Record(runDir, r, changes); err != nil {
		t.Fatal(err)
	}
	if notices := strings.Count(readText(t, filepath.Join(runDir, "notices.jsonl")), NoticeChanged); notices != 1 {
		t.Errorf("notices of the continued run: %d, want 1", notices)
	}
	again, err := ResolveAgain(path, []byte(alphaFlow), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(again); err != nil {
		t.Errorf("the flow expanded again in the container: %v", err)
	}
}

// Its packs were recorded only in the binding.
func TestAHandedOverBoundContinuationRecordsTheRun(t *testing.T) {
	g := newGitPacks(t)
	p := newProject(t)
	path := p.flow("g.yaml", "name: g\nstages:\n  - use: {git: '"+g.url+"', ref: v1, path: packs/review}\n    id: review\n")
	_, start := p.load(path)
	runDir := t.TempDir()
	host, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Pinned: start.Packs, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		t.Fatal(err)
	}
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}

	r, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	if err := Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	if data := readText(t, filepath.Join(runDir, ProvenanceFile)); !strings.Contains(data, g.first) {
		t.Errorf("record %s, want the binding's commit %s", data, g.first)
	}
}

// Nothing is resolved instead.
func TestTakeOverNeedsTheSnapshotAtTheHostsPath(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	_, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	removeSnapshot(t, host.Packs[0].Snapshot.Dir)

	_, err = resolveInContainer(path, handed)
	wantErr(t, err, "stage pack review 1.0.0", host.Packs[0].Snapshot.Dir)
}

// Each snapshot is mounted read-only at the host's path, once.
func TestMergeConfigMountsThePackSnapshots(t *testing.T) {
	p := newProject(t)
	_, r := p.load(p.flow("alpha.yaml", alphaFlow))
	var base config.Config
	base.Docker.ExtraMounts = config.ExtraMounts{{Path: "~/.config/tool"}}

	cfg := MergeConfig(MergeConfig(base, r), r)
	want := config.ExtraMounts{{Path: "~/.config/tool"}, {Path: r.Packs[0].Snapshot.Dir}}
	if !reflect.DeepEqual(cfg.Docker.ExtraMounts, want) {
		t.Errorf("mounts %+v, want %+v", cfg.Docker.ExtraMounts, want)
	}
	if len(base.Docker.ExtraMounts) != 1 {
		t.Errorf("base was modified: %+v", base.Docker.ExtraMounts)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The container's home differs, so a re-read keeps the source the host found for a ~ use.
func TestAReReadInTheContainerKeepsTheHostsSourceOfAUseUnderHome(t *testing.T) {
	p := newProject(t)
	t.Setenv("HOME", t.TempDir())
	writeReviewPack(t, filepath.Join(os.Getenv("HOME"), "packs", "review"), "1.0.0")
	path := p.flow("home.yaml", strings.ReplaceAll(alphaFlow, "../packs/review", "~/packs/review"))
	_, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	taken, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}

	for name, reread := range map[string]func() (Resolved, error){
		"next cycle":    func() (Resolved, error) { return ResolvePinned(path, taken) },
		"budget export": func() (Resolved, error) { return ResolveAgain(path, nil, taken) },
	} {
		r, err := reread()
		if err == nil {
			_, err = Parse(r)
		}
		if err != nil || !reflect.DeepEqual(r.Packs, host.Packs) {
			t.Errorf("%s: packs %+v, %v; want the host's %+v", name, r.Packs, err, host.Packs)
		}
	}
}

func TestARunWhoseFlowDroppedItsPacksIsHandedOver(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, start := p.startRun(path)
	p.flow("alpha.yaml", "name: alpha\nstages:\n  - {id: other, agents: [auto]}\n")
	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	handed, err := HandOver(r, p.changes(r))
	if err != nil {
		t.Fatal(err)
	}
	taken, err := resolveInContainer(path, handed)
	if err != nil || !reflect.DeepEqual(taken.Packs, start.Packs) {
		t.Errorf("the container has packs %+v, %v; want the recorded %+v", taken.Packs, err, start.Packs)
	}
}
