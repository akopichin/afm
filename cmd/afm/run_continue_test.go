package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/stagepack"
)

// openableGateManifest is a script pack whose stage logs "<version> <msg>" and fails until the file open exists, so
// that a run is left unfinished and its pack stage runs again when the run continues. extraParams adds parameters.
const openableGateManifest = `schema_version: 2
kind: stage
name: gate
version: %s
resources: [scripts]
params:
  msg: {default: hello}
  log: {}
  open: {}
%sstage:
  name: Gate
  script: sh ${pack.dir}/scripts/gate.sh ${params.msg} >> ${params.log} && test -f ${params.open}
`

// writeOpenableGate lays out version tag (v1, v2) of the openable gate pack at dir; v2 also declares extra.
func writeOpenableGate(t *testing.T, dir, tag string) {
	t.Helper()
	version, extra := "1.0.0", ""
	if tag == "v2" {
		version, extra = "2.0.0", "  extra: {}\n"
	}
	writeTestFile(t, filepath.Join(dir, stagepack.ManifestFile), fmt.Sprintf(openableGateManifest, version, extra))
	writeTestFile(t, filepath.Join(dir, "scripts", "gate.sh"), "echo \""+tag+" $1\"\n")
}

// openableGateFlow uses the gate pack at use with the message msg; with adds entries to with.
func (pf *pipelineFixture) openableGateFlow(use, msg, with string) string {
	return fmt.Sprintf("name: packed\nstages:\n  - use: %s\n    id: gate\n    with: {msg: %s, log: %s, open: %s%s}\n", use, msg, pf.log, pf.gate, with)
}

// gitGate is a Git repository with the openable gate pack in gate/, version 1 tagged v1.
type gitGate struct {
	url, work, bare string
}

func newGitGate(t *testing.T) *gitGate {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	g := &gitGate{work: filepath.Join(root, "work"), bare: filepath.Join(root, "packs.git")}
	testenv.Git(t, root, "init", "--quiet", "-b", "main", g.work)
	writeOpenableGate(t, filepath.Join(g.work, "gate"), "v1")
	testenv.Git(t, g.work, "add", ".")
	testenv.Git(t, g.work, "commit", "--quiet", "-m", "v1")
	testenv.Git(t, g.work, "tag", "-a", "-m", "v1", "v1")
	testenv.Git(t, root, "clone", "--quiet", "--bare", g.work, g.bare)
	g.url = "file://" + g.bare
	return g
}

// commitV2 commits version 2 of the pack and tags it, moving the tag when force is set; it returns the commit.
func (g *gitGate) commitV2(t *testing.T, tag string, force bool) string {
	t.Helper()
	writeOpenableGate(t, filepath.Join(g.work, "gate"), "v2")
	testenv.Git(t, g.work, "commit", "--quiet", "-am", "v2")
	args := []string{"tag", "-a", "-m", tag, tag}
	push := []string{"push", "--quiet", "--tags", g.bare, "main"}
	if force {
		args = []string{"tag", "-f", "-a", "-m", tag, tag}
		push = []string{"push", "--quiet", "--force", "--tags", g.bare, "main"}
	}
	testenv.Git(t, g.work, args...)
	testenv.Git(t, g.work, push...)
	return testenv.Git(t, g.work, "rev-parse", "HEAD")
}

func (g *gitGate) use(ref string) string {
	return "{git: '" + g.url + "', ref: " + ref + ", path: gate}"
}

// wantRanAgainAs requires the gate to have run again after the before lines of the first start, every time as line.
func (pf *pipelineFixture) wantRanAgainAs(before int, line string) {
	pf.t.Helper()
	lines := pf.logLines()
	for _, l := range lines {
		if l != line {
			pf.t.Fatalf("gate ran %q, want every run as %q", lines, line)
		}
	}
	if len(lines) <= before {
		pf.t.Fatalf("gate ran %q, want it to run again after the first %d", lines, before)
	}
}

// packNotices are the stage pack notices of the run in runDir, as the dashboard replays them.
func packNotices(t *testing.T, runDir string) []map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(runDir, "notices.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var notices []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var n map[string]any
		if json.Unmarshal(sc.Bytes(), &n) == nil && n["type"] == stagepack.NoticeChanged {
			notices = append(notices, n)
		}
	}
	return notices
}

// wantOneWarning requires exactly one warning about the gate stage on the console and one notice in the run's feed,
// both mentioning text.
func (pf *pipelineFixture) wantOneWarning(stderr, text string) {
	pf.t.Helper()
	if strings.Count(stderr, `stage "gate"`) != 1 || !strings.Contains(stderr, text) || !strings.Contains(stderr, "the change applies to a new run") {
		pf.t.Errorf("console: want one warning about stage gate mentioning %q:\n%s", text, stderr)
	}
	runs := pf.runDirs()
	if len(runs) != 1 {
		pf.t.Fatalf("runs = %v, want the one run continued", runs)
	}
	notices := packNotices(pf.t, filepath.Join(pf.root, ".afm", "runs", runs[0]))
	if len(notices) != 1 || notices[0]["stage_id"] != "gate" || !strings.Contains(fmt.Sprint(notices[0]["data"]), text) {
		pf.t.Errorf("feed notices %v, want one for stage gate mentioning %q", notices, text)
	}
}

// A run interrupted on v1 continues on v1 after the flow moved to ref v2 and gave a parameter only v2 has: the stage
// runs as recorded, with the recorded message, and afm warns once instead of refusing the parameter.
func TestContinuedRunKeepsTheRecordedVersionOfAGitPack(t *testing.T) {
	pf := newPackFixture(t)
	g := newGitGate(t)
	flowPath := pf.write("flow.yaml", pf.openableGateFlow(g.use("v1"), "first", ""))
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
	}
	before := len(pf.logLines())
	g.commitV2(t, "v2", false)
	pf.write("flow.yaml", pf.openableGateFlow(g.use("v2"), "second", ", extra: x"))
	pf.openGate()

	code, stdout, stderr := pf.runAfm(flowPath)
	if code != 0 || strings.Contains(stderr, "declares no parameter") {
		t.Fatalf("continue: code=%d\n%s%s", code, stdout, stderr)
	}
	pf.wantRanAgainAs(before, "v1 first")
	pf.wantOneWarning(stderr, "its use in the flow file changed")
}

// An edited pack folder does not reach a continued run; afm warns once, on the console and in the feed.
func TestContinuedRunKeepsTheSnapshotOfAnEditedFolder(t *testing.T) {
	pf := newPackFixture(t)
	pack := filepath.Join(pf.root, "packs", "gate")
	writeOpenableGate(t, pack, "v1")
	flowPath := pf.write("flow.yaml", pf.openableGateFlow("./packs/gate", "first", ""))
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
	}
	before := len(pf.logLines())
	writeOpenableGate(t, pack, "v2")
	pf.openGate()

	code, stdout, stderr := pf.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("continue: code=%d\n%s%s", code, stdout, stderr)
	}
	pf.wantRanAgainAs(before, "v1 first")
	pf.wantOneWarning(stderr, "its source now has other content: version 2.0.0")
}

// A snapshot that is gone while the pack folder changed cannot be rebuilt: the start stops and says what to do.
func TestContinuedRunWithAMissingSnapshotNamesTheWayBack(t *testing.T) {
	pf := newPackFixture(t)
	pack := filepath.Join(pf.root, "packs", "gate")
	writeOpenableGate(t, pack, "v1")
	flowPath := pf.write("flow.yaml", pf.openableGateFlow("./packs/gate", "first", ""))
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
	}
	before := pf.logLines()
	writeOpenableGate(t, pack, "v2")
	unlockTree(pf.home)
	if err := os.RemoveAll(pf.snapshotsRoot()); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := pf.runAfm(flowPath)
	for _, part := range []string{"stage pack gate 1.0.0", "is missing", "put the pack folder back", "--worktree-clear"} {
		if code == 0 || !strings.Contains(stderr, part) {
			t.Errorf("code=%d, stderr does not say %q:\n%s", code, part, stderr)
		}
	}
	if lines := pf.logLines(); len(lines) != len(before) {
		t.Errorf("gate ran %q, want nothing more", lines)
	}
}

// A pipeline whose flow uses a Git pack records the pack's ref and commit in the run's binding, and its run continues
// on that commit after the tag moved, with one warning.
func TestPipelineRunPinsTheGitPacksOfItsFlow(t *testing.T) {
	pf := newPackFixture(t)
	g := newGitGate(t)
	v1 := testenv.Git(t, g.work, "rev-parse", "HEAD")
	dir := pf.writePackage("tpkg", "packed", map[string]string{"flow.yaml": pf.openableGateFlow(g.use("v1"), "first", "")})
	if code, stdout, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
	}
	var packs []stagepack.PackRecord
	if b := pf.bindings(); len(b) != 1 || json.Unmarshal(b[0].StagePacks, &packs) != nil {
		t.Fatalf("bindings %+v", b)
	}
	if len(packs) != 1 || packs[0].Source.Ref != "v1" || packs[0].Commit != v1 || packs[0].Version != "1.0.0" {
		t.Fatalf("stage packs of the binding %+v, want ref v1 at %s", packs, v1)
	}
	before := len(pf.logLines())
	moved := g.commitV2(t, "v1", true)
	pf.openGate()

	code, stdout, stderr := pf.runAfm("--pipeline", dir)
	if code != 0 || !strings.Contains(stdout, "continuing run") {
		t.Fatalf("continue: code=%d\n%s%s", code, stdout, stderr)
	}
	pf.wantRanAgainAs(before, "v1 first")
	pf.wantOneWarning(stderr, moved[:12])
}

// "Save to flow.yaml" in a continued run reads the flow the way the run does: the pack stage as recorded, so a
// parameter only the folder's new version declares does not refuse the export, and the budget the flow has now.
func TestBudgetExportInAContinuedRun(t *testing.T) {
	pf := newPackFixture(t)
	pack := filepath.Join(pf.root, "packs", "gate")
	writeOpenableGate(t, pack, "v1")
	flowPath := pf.write("flow.yaml", pf.openableGateFlow("./packs/gate", "first", ""))
	_, start, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	if err := stagepack.Record(runDir, start); err != nil {
		t.Fatal(err)
	}
	writeOpenableGate(t, pack, "v2")
	pf.write("flow.yaml", pf.openableGateFlow("./packs/gate", "second", ", extra: x"))
	f, packs, err := continueFlow(t.Context(), flowPath, "", runDir)
	if err != nil {
		t.Fatal(err)
	}

	ref := budget.DeclarationRef{Kind: budget.DeclStage, StageID: "gate"}
	if res := newBudgetExporter(flowPath, pf.root, f, packs).Export(t.Context(), ref, budget.Spec{Tokens: 1000}); res.Status != budget.ExportSaved {
		t.Fatalf("export = %+v", res)
	}
	saved, _, err := continueFlow(t.Context(), flowPath, "", runDir)
	if err != nil {
		t.Fatal(err)
	}
	if s := saved.Stages[0]; s.Budget == nil || s.Budget.Tokens != 1000 || !strings.Contains(s.Script, " first ") {
		t.Fatalf("saved stage %+v, want the new budget on the recorded stage", s)
	}
}
