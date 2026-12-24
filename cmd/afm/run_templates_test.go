//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// libraryFlowText is a flow whose templates come from the library entry; a script chooses the stages to add once the
// fixture's gate is open.
func (pf *pipelineFixture) libraryFlowText(entry string) string {
	return "name: library\ntemplates_from:\n  - " + entry + `
stages:
  - id: choose
    script: test -f '` + pf.gate + `' && for dir in '` + pf.root + `'/.afm/runs/*/choose; do cp '` + pf.root + `/plan.json' "$dir/stages.json"; done
  - id: chosen
    depends_on: [choose]
    stages_from: choose/stages.json
`
}

// writeLibraryStep lays out the script pack name in the library folder dir; its stage logs the directory it runs from
// and text, then runs after.
func (pf *pipelineFixture) writeLibraryStep(dir, name, text, after string) {
	pf.t.Helper()
	writeTestFile(pf.t, filepath.Join(dir, name, stagepack.ManifestFile), "schema_version: 2\nkind: stage\nname: "+name+
		"\nversion: 1.0.0\ndescription: Logs a line\nresources: [scripts]\nstage:\n  name: Step\n  script: sh '${pack.dir}/scripts/step.sh'\n")
	writeTestFile(pf.t, filepath.Join(dir, name, "scripts", "step.sh"), "echo \"$(dirname \"$0\") "+text+"\" >> '"+pf.log+"'\n"+after+"\n")
}

// libraryFlow writes a flow with one library, taken by entry, and the stage plan that adds one stage of the pack step.
func (pf *pipelineFixture) libraryFlow(entry string) string {
	pf.write("plan.json", `{"version": 1, "stages": [{"id": "added", "template": "step"}]}`)
	return pf.write("flow.yaml", pf.libraryFlowText(entry))
}

// wantStepRuns requires the added stage to have run times times, each from a snapshot and with text.
func (pf *pipelineFixture) wantStepRuns(times int, text string) {
	pf.t.Helper()
	lines := pf.logLines()
	if len(lines) != times || slices.ContainsFunc(lines, func(l string) bool {
		return !strings.HasPrefix(l, pf.snapshotsRoot()) || !strings.HasSuffix(l, "/scripts "+text)
	}) {
		pf.t.Fatalf("the added stage logged %q, want %d run(s) of a snapshot with %q", lines, times, text)
	}
}

// A stage a plan adds from a library runs the pack's snapshot. A run stopped before the stage was added still adds the
// pack it started with, whatever became of the library, the tag or the flow since.
func TestAContinuedRunAddsStagesFromTheLibraryOfItsStart(t *testing.T) {
	type library struct {
		dir string
		git *gitGate
	}
	edit := func(pf *pipelineFixture, lib library) {
		pf.writeLibraryStep(lib.dir, "step", "edited", "")
		pf.writeLibraryStep(lib.dir, "later", "new", "")
	}
	for name, c := range map[string]struct {
		git    bool
		change func(pf *pipelineFixture, lib library)
		// warnings are the notices by stage id.
		warnings map[string]string
	}{
		"packs edited and added": {change: edit,
			warnings: map[string]string{"templates/step": "now has other content", "templates/later": "not part of this run"}},
		"library gone from the flow and the disk": {change: func(pf *pipelineFixture, lib library) {
			pf.write("flow.yaml", strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", "", 1))
			if err := os.RemoveAll(lib.dir); err != nil {
				pf.t.Fatal(err)
			}
		}, warnings: map[string]string{"templates/step": "no longer comes from a stage pack"}},
		"pick names no pack": {change: func(pf *pipelineFixture, _ library) {
			pf.libraryFlow("{use: ./stages, pick: [step, grind]}")
		}, warnings: map[string]string{"templates_from": `has no stage pack "grind"`}},
		"tag moved": {git: true, change: func(pf *pipelineFixture, lib library) {
			edit(pf, lib)
			lib.git.moveV1(pf.t)
		}, warnings: map[string]string{"templates/step": "now has other content", "templates/later": "not part of this run"}},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPackFixture(t)
			lib, entry := library{dir: filepath.Join(pf.root, "stages")}, "use: ./stages"
			if c.git {
				lib.git = newGitGate(t)
				lib.dir = filepath.Join(lib.git.work, "stages")
				entry = "use: {git: '" + lib.git.url + "', ref: v1, path: stages}"
			}
			pf.writeLibraryStep(lib.dir, "step", "first", "")
			if c.git {
				lib.git.moveV1(t)
			}
			flowPath := pf.libraryFlow(entry)
			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.logLines()) != 0 {
				t.Fatalf("first start: code=%d, log %q\n%s%s", code, pf.logLines(), stdout, stderr)
			}
			c.change(pf, lib)
			pf.openGate()

			code, stdout, stderr := pf.runAfm(flowPath)
			if code != 0 {
				t.Fatalf("continue: code=%d\n%s%s", code, stdout, stderr)
			}
			pf.wantStepRuns(1, "first")
			runs := pf.runDirs()
			if len(runs) != 1 {
				t.Fatalf("runs = %v, want the one run continued", runs)
			}
			notices := packNotices(t, filepath.Join(pf.root, ".afm", "runs", runs[0]))
			if len(notices) != len(c.warnings) {
				t.Errorf("feed notices %v, want one for each of %v", notices, c.warnings)
			}
			for _, n := range notices {
				id := fmt.Sprint(n["stage_id"])
				if want := c.warnings[id]; want == "" || !strings.Contains(fmt.Sprint(n["data"]), want) {
					t.Errorf("notice %v, want %q", n, want)
				}
				line := fmt.Sprintf("\n  stage %q: ", id)
				if id == "templates_from" {
					line = "\n  templates_from[0]: "
				}
				if !strings.Contains(stderr, line) {
					t.Errorf("the console lacks a line %q:\n%s", line, stderr)
				}
			}
		})
	}
}

// moveV1 commits the working tree and moves the tag v1 to it.
func (g *gitGate) moveV1(t *testing.T) {
	t.Helper()
	testenv.Git(t, g.work, "add", "-A")
	testenv.Git(t, g.work, "commit", "--quiet", "-m", "stages")
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1", "v1")
	testenv.Git(t, g.work, "push", "--quiet", "--force", "--tags", g.bare, "main")
}

// Every repeat cycle has the library of the first one, though its first cycle edited the pack and added another.
func TestRepeatKeepsTheLibraryOfTheStart(t *testing.T) {
	pf := newPackFixture(t)
	dir := filepath.Join(pf.root, "stages")
	edited := filepath.Join(pf.root, "edited")
	pf.writeLibraryStep(edited, "step", "edited", "")
	pf.writeLibraryStep(edited, "later", "new", "")
	pf.writeLibraryStep(dir, "step", "first", "cp -R '"+edited+"/.' '"+dir+"'")
	flowPath := pf.libraryFlow("use: ./stages")
	text, err := os.ReadFile(flowPath)
	if err != nil {
		t.Fatal(err)
	}
	pf.write("flow.yaml", "repeat: {max_cycles: 2}\n"+string(text))
	pf.openGate()

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	pf.wantStepRuns(2, "first")
}

// A pipeline's flow takes a library from its resources, and what the pipeline and its options say about a command
// holds for a template that alone uses it.
func TestAPipelineFlowTakesALibraryFromItsResources(t *testing.T) {
	pf := newPackFixture(t)
	dir := pf.writePackage("tpkg", "library", map[string]string{
		pipeline.ManifestFile: "schema_version: 2\nname: tpkg\nversion: 1\nentrypoint: flow.yaml\nagents: agents.yaml\nresources: [stages]\n" +
			"roles:\n  writer: {command: tpkg-writer, description: Writes}\n",
		"agents.yaml": "docker:\n  agents:\n    tpkg-writer: {type: codex, model: from-package}\n",
		"flow.yaml":   pf.libraryFlowText("use: ./stages"),
	})
	pf.write("plan.json", `{"version": 1, "stages": [{"id": "added", "template": "step"}]}`)
	pf.writeLibraryStep(filepath.Join(dir, "stages"), "step", "first", "")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tpkg-writer"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeTestFile(t, filepath.Join(dir, "stages", "write", stagepack.ManifestFile),
		"schema_version: 2\nkind: stage\nname: write\nversion: 1.0.0\nstage: {agents: [auto], command: tpkg-writer}\n")
	pf.openGate()
	options := pf.write("options.yaml", "docker:\n  agents:\n    tpkg-writer: {type: codex, model: from-options}\n")
	if code, stdout, stderr := pf.runAfm("--pipeline", dir, "--pipeline-options", options); code != 0 {
		t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
	}
	pf.wantStepRuns(1, "first")
	b, want := pf.bindings(), config.AgentRecipe{Type: config.RecipeTypeCodex, Model: "from-options"}
	if len(b) != 1 || b[0].Recipes["tpkg-writer"].Identity != want.Identity() {
		t.Fatalf("bindings %+v, want the options' recipe for the template's command", b)
	}
	var packs []stagepack.PackRecord
	if err := json.Unmarshal(b[0].StagePacks, &packs); err != nil || len(packs) != 2 {
		t.Errorf("stage packs of the binding %+v (%v), want the library's", packs, err)
	}
}

// The container adds the stage from the host's snapshot, the library gone by the time it starts.
func TestDockerContainerAddsStagesFromTheHostsLibrary(t *testing.T) {
	h := newPackDockerHarness(t)
	dir := filepath.Join(h.root, "stages")
	h.writeLibraryStep(dir, "step", "first", "")
	flowPath := h.libraryFlow("use: ./stages")
	h.openGate()
	h.beforeContainer = func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	}
	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	h.wantStepRuns(1, "first")
	if indexOf(h.lastCall().argv, readOnlyMount(h.onlySnapshot())) < 0 {
		t.Errorf("argv lacks the mount of the template's snapshot:\n%v", h.lastCall().argv)
	}
}

// The author of a stage plan sees a template only by its description, so afm validate asks for one.
func TestValidateWarnsAboutATemplateWithoutADescription(t *testing.T) {
	pf := newPackFixture(t)
	pf.writeLibraryStep(filepath.Join(pf.root, "stages"), "step", "first", "")
	flowPath := pf.libraryFlow("use: ./stages")
	validate := func() string {
		t.Helper()
		var code int
		stdout, stderr := captureOutput(t, func() { code = runMain([]string{"validate", flowPath}) })
		if code != 0 {
			t.Fatalf("code=%d\n%s%s", code, stdout, stderr)
		}
		return stderr
	}
	if stderr := validate(); strings.Contains(stderr, "description") {
		t.Errorf("the pack describes its template, but afm warns:\n%s", stderr)
	}
	manifest := filepath.Join(pf.root, "stages", "step", stagepack.ManifestFile)
	text, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, manifest, strings.Replace(string(text), "description: Logs a line\n", "description: ' '\n", 1))
	if stderr := validate(); strings.Count(stderr, "warning: ") != 1 || !strings.Contains(stderr, `template "step" has no description`) {
		t.Errorf("want one warning about the template step:\n%s", stderr)
	}
}

// A budget changed in the dashboard is written into a flow with a library, which is read again on the start's packs.
func TestBudgetExportReadsAFlowWithALibrary(t *testing.T) {
	pf := newPackFixture(t)
	dir := filepath.Join(pf.root, "stages")
	pf.writeLibraryStep(dir, "step", "first", "")
	flowPath := pf.libraryFlow("use: ./stages")
	f, packs, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	exp := newBudgetExporter(flowPath, pf.root, f, packs)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if res := exp.Export(t.Context(), budget.DeclarationRef{Kind: budget.DeclFlow}, budget.Spec{Tokens: 1000}); res.Status != budget.ExportSaved {
		t.Fatalf("export = %+v", res)
	}
	if saved, err := os.ReadFile(flowPath); err != nil || !strings.Contains(string(saved), "templates_from:\n  - use: ./stages\n") {
		t.Errorf("the saved flow lost its library: %q, %v", saved, err)
	}
}
