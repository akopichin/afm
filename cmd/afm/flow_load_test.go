package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/config"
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
	pf := newPipelineFixture(t)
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
	pf := newPipelineFixture(t)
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

// A reload that names a pack the run did not start with needs a restart.
func TestRepeatRefusesAPackTheRunDidNotStartWith(t *testing.T) {
	pf := newPipelineFixture(t)
	writeGatePack(t, filepath.Join(pf.root, "packs", "gate"))
	writeGatePack(t, filepath.Join(pf.root, "packs", "other"))
	flowPath := pf.write("flow.yaml", pf.gateFlow("./packs/gate", ""))
	f, start, err := loadFlow(t.Context(), flowPath, "")
	if err != nil {
		t.Fatal(err)
	}
	pf.write("flow.yaml", pf.gateFlow("./packs/other", ""))
	next := cycleLoop{flowPath: flowPath, packs: start, cfg: testCycleConfig()}.reload(f, nil, 1)
	if next.err == nil || !strings.Contains(next.err.Error(), "restart") {
		t.Fatalf("reload error = %v, want a restart hint", next.err)
	}
}

func TestValidateShowsTheExpandedFlow(t *testing.T) {
	pf := newPipelineFixture(t)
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

// Saving a budget rewrites the flow file and checks the result the way afm loads it, packs expanded.
func TestBudgetExportChecksAFlowWithAPack(t *testing.T) {
	pf := newPipelineFixture(t)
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
	pf := newPipelineFixture(t)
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
