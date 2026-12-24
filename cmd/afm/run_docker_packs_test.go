//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// skilledGateManifest is a script stage pack with a skill library: under Docker the library passes the host's check
// only once the pack's snapshot is a mount.
const skilledGateManifest = `schema_version: 2
kind: stage
name: gate
version: 1.0.0
resources: [scripts, skills]
params:
  log: {}
stage:
  name: Gate
  skills_dir: skills
  script: sh ${pack.dir}/scripts/gate.sh >> ${params.log}
`

// newPackDockerHarness is the Docker harness with a home and temporary files of the container's own: a pack the container
// resolved itself would be another snapshot than the host's.
func newPackDockerHarness(t *testing.T) *dockerHarness {
	t.Helper()
	h := newScriptDockerHarness(t)
	containerHome := t.TempDir()
	t.Cleanup(func() { unlockTree(containerHome) })
	h.containerEnv = []string{"HOME=" + containerHome, "TMPDIR=" + t.TempDir()}
	return h
}

// runRecord is the stage-packs.json of the harness's only run.
func (h *dockerHarness) runRecord() string {
	h.t.Helper()
	runs := h.runDirs()
	if len(runs) != 1 {
		h.t.Fatalf("runs = %v", runs)
	}
	data, err := os.ReadFile(filepath.Join(h.root, ".afm", "runs", runs[0], stagepack.ProvenanceFile))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

// onlySnapshot is the one pack snapshot in the host's cache.
func (h *dockerHarness) onlySnapshot() string {
	h.t.Helper()
	entries, err := os.ReadDir(h.snapshotsRoot())
	if err != nil || len(entries) != 1 {
		h.t.Fatalf("snapshots %v (%v), want one", entries, err)
	}
	return filepath.Join(h.snapshotsRoot(), entries[0].Name())
}

func readOnlyMount(dir string) string { return dir + ":" + dir + ":ro" }

// The host mounts each pack snapshot read-only at its own path and hands the container the flow it expanded, through a
// launch record it removes once docker returns.
func TestDockerRunMountsThePackSnapshotsAndHandsOverTheExpandedFlow(t *testing.T) {
	h := newPackDockerHarness(t)
	pack := filepath.Join(h.root, "packs", "gate")
	writeTestFile(t, filepath.Join(pack, stagepack.ManifestFile), skilledGateManifest)
	writeTestFile(t, filepath.Join(pack, "scripts", "gate.sh"), "echo gate\n")
	writeTestFile(t, filepath.Join(pack, "skills", "check", "SKILL.md"), "# check\n")
	flowPath := h.write("flow.yaml", "name: packed\nstages:\n  - use: ./packs/gate\n    id: gate\n    with: {log: "+h.log+"}\n")
	var launch string
	var handed []byte
	docker.SetExecFunc(func(_ string, argv, env []string) error {
		h.calls = append(h.calls, dockerCall{argv: slices.Clone(argv), env: slices.Clone(env)})
		for _, arg := range argv {
			if path, ok := strings.CutPrefix(arg, "--flow-launch="); ok {
				launch = path
				handed, _ = os.ReadFile(path)
			}
		}
		return nil
	})

	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 || len(h.calls) != 1 {
		t.Fatalf("code=%d calls=%d\n%s%s", code, len(h.calls), stdout, stderr)
	}
	snapshot := h.onlySnapshot()
	if argv := h.lastCall().argv; indexOf(argv, readOnlyMount(snapshot)) < 0 {
		t.Fatalf("argv lacks the read-only snapshot mount %q:\n%v", readOnlyMount(snapshot), argv)
	}
	if filepath.Dir(launch) != launchRecordDir() || !strings.Contains(string(handed), snapshot) {
		t.Fatalf("launch record %q in %s: %s", launch, launchRecordDir(), handed)
	}
	if _, err := os.Stat(launch); !os.IsNotExist(err) {
		t.Fatalf("the host must remove the launch record after docker returns: %v", err)
	}
}

// The container runs the flow the host expanded, on the host's snapshot, without reaching the pack's repository (gone
// by the time it starts) and without a snapshot of its own (its home is another).
func TestDockerContainerRunsTheHostsExpansionWithoutThePackSource(t *testing.T) {
	h := newPackDockerHarness(t)
	g := newGitGate(t)
	flowPath := h.write("flow.yaml", h.openableGateFlow(g.use("v1"), "first", ""))
	h.openGate()
	h.beforeContainer = func() {
		if err := os.RemoveAll(g.bare); err != nil {
			t.Error(err)
		}
	}

	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	if lines := h.logLines(); !slices.Equal(lines, []string{"v1 first"}) {
		t.Fatalf("gate ran %q, want v1 once\n%s", lines, h.output.String())
	}
	if record := h.runRecord(); !strings.Contains(record, h.onlySnapshot()) {
		t.Errorf("the run recorded %s, want the host's snapshot %s", record, h.onlySnapshot())
	}
}

// A pipeline's flow is handed over the same way: its local pack runs from the host's snapshot of it.
func TestDockerPipelineRunsTheHostsExpansionOfItsFlow(t *testing.T) {
	h := newPackDockerHarness(t)
	manifest := "schema_version: 2\nname: tpkg\nversion: 1.0.0\nentrypoint: flow.yaml\nresources: [packs]\n"
	dir := h.writePackage("tpkg", "packed", map[string]string{pipeline.ManifestFile: manifest, "flow.yaml": h.openableGateFlow("./packs/gate", "first", "")})
	writeOpenableGate(t, filepath.Join(dir, "packs", "gate"), "v1")
	h.openGate()

	code, stdout, stderr := h.runAfm("--pipeline", dir)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	var packs []stagepack.PackRecord
	if b := h.bindings(); len(b) != 1 || json.Unmarshal(b[0].StagePacks, &packs) != nil || len(packs) != 1 {
		t.Fatalf("bindings %+v", b)
	}
	if snapshot := packs[0].Snapshot.Dir; !strings.HasPrefix(snapshot, h.snapshotsRoot()) || indexOf(h.lastCall().argv, readOnlyMount(snapshot)) < 0 {
		t.Errorf("the pack ran from %s, want the host's snapshot under %s, mounted", snapshot, h.snapshotsRoot())
	}
	if lines := h.logLines(); !slices.Equal(lines, []string{"v1 first"}) {
		t.Errorf("gate ran %q, want v1 once", lines)
	}
}

// A Docker run continued after the pack's tag moved mounts the snapshot the run recorded, not the moved tag's, runs
// on it, and warns once about the move the host found: the container cannot reach the repository to find it.
func TestDockerContinuedRunMountsTheRecordedSnapshot(t *testing.T) {
	h := newPackDockerHarness(t)
	g := newGitGate(t)
	flowPath := h.write("flow.yaml", h.openableGateFlow(g.use("v1"), "first", ""))
	if code, stdout, stderr := h.runAfm(flowPath); code != 0 {
		t.Fatalf("first start: code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	recorded := h.onlySnapshot()
	before := len(h.logLines())
	moved := g.commitV2(t, "v1", true)
	h.openGate()
	h.beforeContainer = func() {
		if err := os.RemoveAll(g.bare); err != nil {
			t.Error(err)
		}
	}
	h.output.Reset()

	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("continue: code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	argv := h.lastCall().argv
	if indexOf(argv, readOnlyMount(recorded)) < 0 {
		t.Errorf("argv lacks the recorded snapshot %q:\n%v", readOnlyMount(recorded), argv)
	}
	entries, _ := os.ReadDir(h.snapshotsRoot())
	for _, e := range entries {
		if dir := filepath.Join(h.snapshotsRoot(), e.Name()); dir != recorded && indexOf(argv, readOnlyMount(dir)) >= 0 {
			t.Errorf("argv mounts %s, a snapshot the run did not start on", dir)
		}
	}
	h.wantRanAgainAs(before, "v1 first")
	h.wantOneWarning(warningLines(h.output.String()), moved[:12])
}

// warningLines are afm's warnings in the container's output, which also holds the engine's log about the same stages.
func warningLines(out string) string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "warning:") || strings.HasPrefix(line, "  stage ") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// The launch record and the chosen run are the host's hand-over to its own container: a run on the host refuses them.
func TestHandOverIsRefusedOutsideTheContainer(t *testing.T) {
	pf := newPackFixture(t)
	flowPath := pf.write("flow.yaml", pf.packageFlow("plain"))
	for flag, value := range map[string]string{"--flow-launch": filepath.Join(launchRecordDir(), "x.json"), "--prepared-run": ""} {
		code, _, stderr := pf.runAfm(flag+"="+value, flowPath)
		if code == 0 || !strings.Contains(stderr, flag+" is internal") {
			t.Fatalf("%s: code=%d stderr=%s", flag, code, stderr)
		}
	}
	if runs := pf.runDirs(); len(runs) != 0 {
		t.Errorf("a refused command started runs %v", runs)
	}
}

// A "--" before or after the flow path keeps the host's expansion: the launch record's flag goes before the "--",
// where the container reads it as a flag, so the container never looks for the pack's repository (gone by then).
func TestDockerRunOfAFlowAfterTheEndOfFlagsRunsTheHostsExpansion(t *testing.T) {
	for name, args := range map[string]func(flowPath string) []string{
		"-- flow.yaml": func(flowPath string) []string { return []string{"--", flowPath} },
		"flow.yaml --": func(flowPath string) []string { return []string{flowPath, "--"} },
	} {
		t.Run(name, func(t *testing.T) {
			h := newPackDockerHarness(t)
			g := newGitGate(t)
			flowPath := h.write("flow.yaml", h.openableGateFlow(g.use("v1"), "first", ""))
			h.openGate()
			h.beforeContainer = func() {
				if err := os.RemoveAll(g.bare); err != nil {
					t.Error(err)
				}
			}

			code, stdout, stderr := h.runAfm(args(flowPath)...)
			if code != 0 {
				t.Fatalf("code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
			}
			if lines := h.logLines(); !slices.Equal(lines, []string{"v1 first"}) {
				t.Fatalf("gate ran %q, want v1 once\n%s", lines, h.output.String())
			}
		})
	}
}

// A pipeline whose flow uses stage packs is handed over in a launch record of a newer version: an image whose afm
// predates the hand-over refuses it instead of reading the flow without its packs. Other pipelines keep version 1.
func TestPipelineLaunchRecordOfAFlowWithPacksHasANewerVersion(t *testing.T) {
	h := newPackDockerHarness(t)
	manifest := "schema_version: 2\nname: packed\nversion: 1.0.0\nentrypoint: flow.yaml\nresources: [packs]\n"
	packed := h.writePackage("packed", "packed", map[string]string{pipeline.ManifestFile: manifest, "flow.yaml": h.openableGateFlow("./packs/gate", "first", "")})
	writeOpenableGate(t, filepath.Join(packed, "packs", "gate"), "v1")
	plain := h.writePackage("plain", "plain", nil)
	var version int
	docker.SetExecFunc(func(_ string, argv, _ []string) error {
		for _, arg := range argv {
			if path, ok := strings.CutPrefix(arg, "--pipeline-launch="); ok {
				data, err := os.ReadFile(path)
				var rec struct{ Version int }
				if err == nil {
					err = json.Unmarshal(data, &rec)
				}
				if err != nil {
					t.Error(err)
				}
				version = rec.Version
			}
		}
		return nil
	})

	for dir, want := range map[string]int{packed: 2, plain: 1} {
		version = 0
		if code, stdout, stderr := h.runAfm("--pipeline", dir); code != 0 || version != want {
			t.Errorf("%s: launch record version %d, want %d (code=%d)\n%s%s", filepath.Base(dir), version, want, code, stdout, stderr)
		}
	}
}

// A pack under ~ is the host's home; the container has another. Its second repeat cycle reads the flow again on the
// host's snapshot, as the first cycle did.
func TestDockerRepeatOfAPackUnderHomeKeepsTheHostsSnapshot(t *testing.T) {
	h := newPackDockerHarness(t)
	writeOpenableGate(t, filepath.Join(h.home, "packs", "gate"), "v1")
	flow := strings.Replace(h.openableGateFlow("~/packs/gate", "first", ""), "stages:", "repeat: {max_cycles: 2}\nstages:", 1)
	flowPath := h.write("flow.yaml", flow)
	h.openGate()

	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s\n%s", code, stdout, stderr, h.output.String())
	}
	if lines := h.logLines(); !slices.Equal(lines, []string{"v1 first", "v1 first"}) {
		t.Fatalf("gate ran %q, want v1 in both cycles\n%s", lines, h.output.String())
	}
}
