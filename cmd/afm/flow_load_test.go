package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

const gatePackManifest = `schema_version: 2
kind: stage
name: gate
version: 1.0.0
agents: agents.yaml
resources: [scripts]
params:
  msg: {default: hello}
  log: {}
stage:
  name: Gate
  script: sh ${pack.dir}/scripts/gate.sh ${params.msg} >> ${params.log}
`

// writeGatePack lays out a script stage pack at dir; its gate prints the directory it runs from and its argument.
func writeGatePack(t *testing.T, dir string) {
	t.Helper()
	for rel, content := range map[string]string{
		stagepack.ManifestFile: gatePackManifest,
		"agents.yaml":          "docker:\n  agents:\n    gate-codex: {type: codex, model: from-pack}\n",
		"scripts/gate.sh":      "echo \"$(dirname \"$0\") $1\"\n",
	} {
		writeTestFile(t, filepath.Join(dir, rel), content)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newPackFixture is a pipeline fixture whose temporary files stay in the test's own directory.
func newPackFixture(t *testing.T) *pipelineFixture {
	t.Helper()
	pf := newPipelineFixture(t)
	useTestTempDir(t)
	return pf
}

// useTestTempDir keeps temporary files, the flow the parser reads among them, in the test's own directory.
func useTestTempDir(t *testing.T) {
	t.Helper()
	tmp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
}

// gateFlow uses the gate pack at use; extra is appended to the use-site stage.
func (pf *pipelineFixture) gateFlow(use, extra string) string {
	return "name: packed\nstages:\n  - use: " + use + "\n    id: gate\n    with: {msg: from-flow, log: " + pf.log + "}\n" + extra
}

func (pf *pipelineFixture) snapshotsRoot() string {
	return pipeline.SnapshotsRoot(filepath.Join(pf.home, ".afm", "cache", "pipelines"))
}

// A plain flow file that uses a pack runs the pack's stage from its snapshot, with the flow's parameters, and the
// run directory keeps the expanded flow.
func TestRunExpandsAStagePackAndRecordsTheExpandedFlow(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	flowPath := pf.write("flow.yaml", pf.gateFlow("./packs/gate", ""))

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	lines := pf.logLines()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], pf.snapshotsRoot()) || !strings.HasSuffix(lines[0], "/scripts from-flow") {
		t.Fatalf("gate printed %q, want the snapshot's scripts directory and the flow's message", lines)
	}
	runs := pf.runDirs()
	if len(runs) != 1 {
		t.Fatalf("runs = %v", runs)
	}
	resolved, err := os.ReadFile(filepath.Join(pf.root, ".afm", "runs", runs[0], stagepack.ResolvedFile))
	if err != nil || !strings.Contains(string(resolved), "gate.sh from-flow >> "+pf.log) {
		t.Fatalf("expanded flow in the run directory: %q, %v", resolved, err)
	}
}

// Every repeat cycle of one afm run uses the pack snapshot taken at start, although the pack folder changed after
// the first cycle.
func TestRepeatKeepsThePackSnapshotsOfTheStart(t *testing.T) {
	pf := newPackFixture(t)
	pack := filepath.Join(pf.root, "packs", "gate")
	writeGatePack(t, pack)
	edit := "    script_after: echo 'echo edited >> " + pf.log + "' > " + filepath.Join(pack, "scripts", "gate.sh") + "\n"
	flowPath := pf.write("flow.yaml", strings.Replace(pf.gateFlow("./packs/gate", edit), "stages:", "repeat: {max_cycles: 2}\nstages:", 1))

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if lines := pf.logLines(); len(lines) != 2 || lines[0] != lines[1] || !strings.HasPrefix(lines[0], pf.snapshotsRoot()) {
		t.Fatalf("both cycles must run the start snapshot: %q", lines)
	}
}

// A reload that names a pack the run did not start with needs a restart, also a tag YAML reads as the same number.
func TestRepeatRefusesAPackTheRunDidNotStartWith(t *testing.T) {
	for name, uses := range map[string]func(t *testing.T, pf *pipelineFixture) (start, next string){
		"another folder": func(t *testing.T, pf *pipelineFixture) (string, string) {
			writeOpenableGate(t, filepath.Join(pf.root, "packs", "gate"), "v1")
			writeOpenableGate(t, filepath.Join(pf.root, "packs", "other"), "v1")
			return "./packs/gate", "./packs/other"
		},
		"tag 1.10 after 1.1": func(t *testing.T, _ *pipelineFixture) (string, string) {
			g := newGitGate(t)
			for _, tag := range []string{"1.1", "1.10"} {
				testenv.Git(t, g.work, "tag", "-a", "-m", tag, tag)
				testenv.Git(t, g.work, "push", "--quiet", g.bare, "refs/tags/"+tag)
			}
			return g.use("1.1"), g.use("1.10")
		},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPackFixture(t)
			first, second := uses(t, pf)
			flowPath := pf.write("flow.yaml", pf.openableGateFlow(first, "first", ""))
			f, start, err := loadFlow(t.Context(), flowPath, "")
			if err != nil {
				t.Fatal(err)
			}
			pf.write("flow.yaml", pf.openableGateFlow(second, "first", ""))
			next := cycleLoop{flowPath: flowPath, packs: start, cfg: testCycleConfig()}.reload(f, start, nil, 1)
			if next.err == nil || !strings.Contains(next.err.Error(), "restart") {
				t.Fatalf("reload error = %v, want a restart hint", next.err)
			}
		})
	}
}

func TestValidateShowsTheExpandedFlow(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	flowPath := pf.write("flow.yaml", pf.gateFlow("./packs/gate", ""))

	var code int
	stdout, stderr := captureOutput(t, func() { code = runMain([]string{"validate", "--show-resolved", flowPath}) })
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, part := range []string{
		`# stage "gate": gate 1.0.0, local ` + filepath.Join(pf.root, "packs", "gate"),
		"#   params: log=" + pf.log + " (flow), msg=from-flow (flow)",
		"#   from the pack: name, script",
		"script: sh " + pf.snapshotsRoot(),
		`# OK: "packed" — 1 stage(s), valid`,
	} {
		if !strings.Contains(stdout, part) {
			t.Errorf("validate output lacks %q:\n%s", part, stdout)
		}
	}

	// The final stage is checked by the flow parser, and its error names the pack.
	invalid := pf.write("bad.yaml", pf.gateFlow("./packs/gate", "    interactive: true\n"))
	stdout, stderr = captureOutput(t, func() { code = runMain([]string{"validate", invalid}) })
	if code == 0 || !strings.Contains(stderr, `cannot be combined with interactive`) || !strings.Contains(stderr, `stage "gate" comes from stage pack gate 1.0.0`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// Both commands that read a flow for a run tell once about a token written into it, without printing it.
func TestATokenInPackParametersIsWarnedAbout(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	token := "ghp_" + strings.Repeat("a1B2", 9)
	flowPath := pf.write("flow.yaml", strings.ReplaceAll(pf.gateFlow("./packs/gate", ""), "from-flow", token))

	var validateCode int
	_, validateErr := captureOutput(t, func() { validateCode = runMain([]string{"validate", flowPath}) })
	runCode, _, runErr := pf.runAfm(flowPath)
	for command, got := range map[string]struct {
		code   int
		stderr string
	}{"validate": {validateCode, validateErr}, "run": {runCode, runErr}} {
		if got.code != 0 || strings.Count(got.stderr, "looks like an access token") != 1 || strings.Contains(got.stderr, token) {
			t.Errorf("afm %s: code=%d stderr=%q, want one warning without the token", command, got.code, got.stderr)
		}
	}
}

// Saving a budget rewrites the flow file and checks the result the way afm loads it, packs expanded.
func TestBudgetExportChecksAFlowWithAPack(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	flowPath := pf.write("flow.yaml", pf.gateFlow("./packs/gate", ""))
	f, packs, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	exp := newBudgetExporter(flowPath, pf.root, f, packs)
	res := exp.Export(t.Context(), budget.DeclarationRef{Kind: budget.DeclFlow}, budget.Spec{Tokens: 1000})
	if res.Status != budget.ExportSaved {
		t.Fatalf("export = %+v", res)
	}
}

// A pipeline's flow takes stage packs from its own resources; the pipeline's recipes win over the pack's.
func TestPipelineFlowUsesAPackFromItsResources(t *testing.T) {
	pf := newPackFixture(t)
	files := map[string]string{
		pipeline.ManifestFile: "schema_version: 2\nname: tpkg\nversion: 1\nentrypoint: flow.yaml\nagents: agents.yaml\nresources: [packs]\n",
		"agents.yaml":         "docker:\n  agents:\n    tpkg-codex: {type: codex, model: m}\n",
		"flow.yaml":           pf.gateFlow("./packs/gate", ""),
	}
	dir := pf.writePackage("tpkg", "packed", files)
	writeGatePack(t, filepath.Join(dir, "packs", "gate"))
	if code, stdout, stderr := pf.runAfm("--pipeline", dir); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if lines := pf.logLines(); len(lines) != 1 || !strings.HasSuffix(lines[0], "/scripts from-flow") {
		t.Fatalf("gate printed %q", lines)
	}

	loaded, _, err := loadFreshPipeline(t.Context(), pipeline.Source{Kind: pipeline.SourceLocal, Location: dir})
	if err != nil {
		t.Fatal(err)
	}
	base := testCycleConfig()
	base.Docker.Agents = map[string]config.AgentRecipe{"gate-codex": {Type: "codex", Model: "from-config"}}
	setup, err := assemblePipeline(base, loaded, pipeline.Source{Kind: pipeline.SourceLocal, Location: dir}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := setup.cfg.Docker.Agents["gate-codex"].Model; got != "from-config" {
		t.Errorf("gate-codex model = %q, the configuration must win over the pack", got)
	}
	if got := setup.cfg.Docker.Agents["tpkg-codex"].Model; got != "m" {
		t.Errorf("tpkg-codex model = %q", got)
	}

	outside := pf.writePackage("opkg", "packed", map[string]string{"flow.yaml": pf.gateFlow(filepath.Join(pf.root, "packs", "gate"), "")})
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	if code, stdout, stderr := pf.runAfm("--pipeline", outside); code == 0 || !strings.Contains(stderr, "outside the pipeline package") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// A flow piped to afm validate is read once: the parser gets the bytes the check for packs read.
func TestValidateReadsAFlowFromAPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/fd")
	}
	useTestTempDir(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close() //nolint:errcheck
	if _, err := w.WriteString("name: example\nstages:\n  - id: a\n    name: A\n    agents: [auto]\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_, msg, err := validateFlowFile(t.Context(), fmt.Sprintf("/dev/fd/%d", r.Fd()), nil)
	if err != nil || msg != `OK: "example" — 1 stage(s), valid` {
		t.Fatalf("validate from a pipe: %q, %v", msg, err)
	}
}

// The whole output of --show-resolved is one YAML document, the flow afm parses: a multi-line parameter and a flow
// file without a final newline stay inside the comments and the document.
func TestValidateShowResolvedPrintsOneYAMLDocument(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	for name, content := range map[string]string{
		"multi-line parameter": "name: packed\nstages:\n  - use: ./packs/gate\n    id: gate\n    with:\n      log: " + pf.log +
			"\n      msg: |\n        two\n        lines: here\n",
		"no final newline": "name: plain\nstages:\n  - id: a\n    name: A\n    agents: [auto]",
		// A line break added after the last line would become part of the script.
		"block scalar without a final newline": "name: plain\nstages:\n  - id: a\n    script: |\n      echo ok",
	} {
		t.Run(name, func(t *testing.T) {
			flowPath := pf.write("flow.yaml", content)
			_, packs, err := loadFlow(t.Context(), flowPath, "")
			if err != nil {
				t.Fatal(err)
			}
			var code int
			stdout, stderr := captureOutput(t, func() { code = runMain([]string{"validate", "--show-resolved", flowPath}) })
			if code != 0 {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			var got, want any
			if err := yaml.Unmarshal(packs.Bytes(), &want); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal([]byte(stdout), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("output is not the flow afm parses (%v):\n%s", err, stdout)
			}
			if !strings.HasPrefix(stdout, "# OK: ") {
				t.Errorf("the verdict does not lead the output:\n%s", stdout)
			}
		})
	}
}

// A parameter in a typed field of a pack stage does not stop saving a budget: the declarations are read from the
// flow expanded on the run's packs, and a pack stage's budget is written next to its use.
func TestBudgetExportReadsTheExpandedFlow(t *testing.T) {
	pf := newPackFixture(t)
	writeTestFile(t, filepath.Join(pf.root, "packs", "rev", stagepack.ManifestFile), `schema_version: 2
kind: stage
name: rev
version: 1.0.0
params:
  n: {type: int, default: 1}
stage:
  name: Review
  agents: [auto]
  budget: {tokens: 500}
`)
	flowPath := pf.write("flow.yaml", `name: budgeted
stages:
  - id: build
    name: Build
    agents: [auto]
  - use: ./packs/rev
    id: review
    depends_on: [build]
    max_parallel: ${params.n}
    with: {n: 2}
`)
	f, packs, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	exp := newBudgetExporter(flowPath, pf.root, f, packs)
	for _, ref := range []budget.DeclarationRef{{Kind: budget.DeclFlow}, {Kind: budget.DeclStage, StageID: "review"}} {
		if res := exp.Export(t.Context(), ref, budget.Spec{Tokens: 1000}); res.Status != budget.ExportSaved {
			t.Fatalf("export %+v = %+v", ref, res)
		}
	}
	saved, _, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	review := saved.Stages[1]
	if saved.Budget == nil || saved.Budget.Tokens != 1000 || review.Budget == nil || review.Budget.Tokens != 1000 || review.MaxParallel != 2 {
		t.Fatalf("saved flow budget %+v, stage %+v", saved.Budget, review)
	}
}

// Every cycle runs with the recipes of the packs its own flow uses: a pack the flow dropped takes its recipes along.
func TestRepeatCycleConfigHasOnlyTheRecipesOfItsPacks(t *testing.T) {
	pf := newPackFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	flowPath := pf.write("flow.yaml", "repeat: {max_cycles: 2}\n"+pf.gateFlow("./packs/gate", ""))
	var recipes []bool
	prev := executeCycle
	executeCycle = func(_ context.Context, _ *flow.Flow, cfg config.Config, _ []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
		_, has := cfg.Docker.Agents["gate-codex"]
		recipes = append(recipes, has)
		pf.write("flow.yaml", "name: packed\nrepeat: {max_cycles: 2}\nstages:\n  - id: gate\n    name: Gate\n    script: \"true\"\n")
		opts.afterRun()
		return cycleResult{RunID: fmt.Sprintf("packed-%d", opts.cycle), Completed: true}, nil
	}
	t.Cleanup(func() { executeCycle = prev })

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !slices.Equal(recipes, []bool{true, false}) {
		t.Fatalf("cycles saw the pack recipe %v, want only the first", recipes)
	}
}

// memory rebuild prepares its agent with the recipes of the packs the flow uses, as afm run does: the command a
// pack's recipe defines is generated in the container, not looked up on the host.
func TestMemoryRebuildUsesTheRecipesOfThePacks(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(func() { unlockTree(home) }) // snapshots are read-only
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	withFakeMemoryPipeline(t)
	useTestTempDir(t)
	dir := chdirTemp(t)
	t.Setenv("AFM_IN_DOCKER", "")
	t.Cleanup(config.SwapContainerMarkerPresent(func() bool { return false }))
	bin := t.TempDir()
	for _, name := range []string{"docker", "codex"} {
		writeTestFile(t, filepath.Join(bin, name), "#!/bin/sh\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var argv []string
	docker.SetExecFunc(func(_ string, a []string, _ []string) error { argv = a; return nil })
	t.Cleanup(docker.ResetExecFunc)

	writeTestFile(t, filepath.Join(dir, ".afm", "config.yaml"), "docker:\n  enabled: true\n  autoShim: true\nclient:\n  command: mem-codex\n")
	pack := filepath.Join(dir, "packs", "mem")
	writeTestFile(t, filepath.Join(pack, stagepack.ManifestFile), "schema_version: 2\nkind: stage\nname: mem\nversion: 1.0.0\n"+
		"agents: agents.yaml\nstage:\n  name: Build\n  agents: [auto]\n  reflect: {file: s1.md, mode: rw}\n")
	writeTestFile(t, filepath.Join(pack, "agents.yaml"), "docker:\n  agents:\n    mem-codex: {type: codex, model: m}\n")
	flowPath := writeFlowFile(t, dir, "flow.yaml", "name: testflow\nmemory:\n  path: memory\nstages:\n  - use: ./packs/mem\n    id: s1\n")
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa", map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	if err := rebuildHandler(t.Context(), rebuildOptions{FlowArg: flowPath, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	// Only a codex recipe mounts the host's Codex state.
	if !slices.Contains(argv, filepath.Join(home, ".codex")+":/tmp/host-codex:ro") {
		t.Fatalf("docker argv %q: the pack's codex recipe was not used", argv)
	}
}

// The budget of a pack stage whose id a parameter builds is written next to its use; the id template stays.
func TestBudgetExportFindsAStageWhoseIDAParameterBuilds(t *testing.T) {
	pf := newPackFixture(t)
	writeTestFile(t, filepath.Join(pf.root, "packs", "rev", stagepack.ManifestFile),
		"schema_version: 2\nkind: stage\nname: rev\nversion: 1.0.0\nparams:\n  lang: {}\nstage:\n  name: Review\n  agents: [auto]\n")
	flowPath := pf.write("flow.yaml", "name: budgeted\nstages:\n  - use: ./packs/rev\n    id: review-${params.lang}\n    with: {lang: ru}\n")
	f, packs, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	ref := budget.DeclarationRef{Kind: budget.DeclStage, StageID: "review-ru"}
	if res := newBudgetExporter(flowPath, pf.root, f, packs).Export(t.Context(), ref, budget.Spec{Tokens: 1000}); res.Status != budget.ExportSaved {
		t.Fatalf("export = %+v", res)
	}
	saved, _, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if s := saved.Stages[0]; s.ID != "review-ru" || s.Budget == nil || s.Budget.Tokens != 1000 {
		t.Fatalf("saved stage %+v", s)
	}
	raw, err := os.ReadFile(flowPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"  - use: ./packs/rev\n", "    id: review-${params.lang}\n"} {
		if !strings.Contains(string(raw), kept) {
			t.Errorf("saved file lacks %q:\n%s", kept, raw)
		}
	}
}

// In the container each flow is checked with the recipes of its own packs: a stage that keeps the command of a
// dropped pack needs a mount the container was not started with.
func TestRepeatInContainerRefusesTheCommandOfADroppedPack(t *testing.T) {
	pf := newPackFixture(t)
	t.Setenv("AFM_IN_DOCKER", "1")
	writeTestFile(t, filepath.Join(pf.root, "packs", "rev", stagepack.ManifestFile),
		"schema_version: 2\nkind: stage\nname: rev\nversion: 1.0.0\nagents: agents.yaml\nstage:\n  name: Review\n  agents: [auto]\n  command: rev-codex\n")
	writeTestFile(t, filepath.Join(pf.root, "packs", "rev", "agents.yaml"), "docker:\n  agents:\n    rev-codex: {type: codex, model: m}\n")
	flowPath := pf.write("flow.yaml", "name: packed\nrepeat: {max_cycles: 3}\nstages:\n  - use: ./packs/rev\n    id: review\n")
	f, start, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	pf.write("flow.yaml", "name: packed\nrepeat: {max_cycles: 3}\nstages:\n  - id: review\n    name: Review\n    agents: [auto]\n    command: rev-codex\n")
	autoShim := true
	l := cycleLoop{flowPath: flowPath, packs: start, cfg: config.Config{Docker: config.DockerConfig{AutoShim: &autoShim}}}
	next := l.reload(f, start, nil, 1)
	if next.err == nil || !strings.Contains(next.err.Error(), "docker") || !strings.Contains(next.err.Error(), "restart") {
		t.Fatalf("reload error = %v, want a restart for the changed docker projection", next.err)
	}
}

// The budget of a helper whose profile a parameter names is written into its own block next to the use; the profile
// template stays, and a helper after it is still found by its position.
func TestBudgetExportFindsAHelperWhoseProfileAParameterNames(t *testing.T) {
	pf := newPackFixture(t)
	writeTestFile(t, filepath.Join(pf.root, "packs", "rev", stagepack.ManifestFile),
		"schema_version: 2\nkind: stage\nname: rev\nversion: 1.0.0\nparams:\n  reviewer: {}\nstage:\n  name: Review\n  agents: [auto]\n  command: claude\n")
	flowPath := pf.write("flow.yaml", `name: budgeted
stages:
  - use: ./packs/rev
    id: review
    with: {reviewer: qa}
    assistants:
      - profile: ${params.reviewer}
        title: Reviewer
      - profile: tester
`)
	for _, profile := range []string{"qa", "tester"} {
		f, packs, err := loadFlow(t.Context(), flowPath, "")
		if err != nil {
			t.Fatal(err)
		}
		ref := budget.DeclarationRef{Kind: budget.DeclStageAssistant, StageID: "review", Profile: profile}
		if res := newBudgetExporter(flowPath, pf.root, f, packs).Export(t.Context(), ref, budget.Spec{Tokens: 1000}); res.Status != budget.ExportSaved {
			t.Fatalf("export %s = %+v", profile, res)
		}
	}
	saved, _, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range saved.Stages[0].Assistants {
		if a.Budget == nil || a.Budget.Tokens != 1000 {
			t.Errorf("helper %s budget %+v", a.Profile, a.Budget)
		}
	}
	raw, err := os.ReadFile(flowPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "      - profile: ${params.reviewer}\n") {
		t.Errorf("saved file lost the profile template:\n%s", raw)
	}
}
