//go:build !windows

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/stagepack"
)

// runAfmBetween is runAfm with other starts let in at the first moment this one has read its flow (or its pipeline) and
// has not chosen a run yet.
func (pf *pipelineFixture) runAfmBetween(others func(), args ...string) (stderr string, err error) {
	pf.t.Helper()
	letIn := func() {
		once := others
		others = func() {}
		once()
	}
	root := newRootCmdWith(runDeps{
		readFlow: func(ctx context.Context, path string, opts stagepack.Options) (*flow.Flow, stagepack.Resolved, error) {
			f, packs, err := readFlow(ctx, path, opts)
			letIn()
			return f, packs, err
		},
		preparePipeline: func(ctx context.Context, flags pipelineFlags, base config.Config, worktreeName string, clearWorktree, clearForce, forceNew bool) (*pipelinePlan, error) {
			plan, err := preparePipelineRun(ctx, flags, base, worktreeName, clearWorktree, clearForce, forceNew)
			letIn()
			return plan, err
		},
	})
	root.SetArgs(append([]string{"run", "--dir", pf.root, "--port=0"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	_, stderr = captureOutput(pf.t, func() { err = root.ExecuteContext(pf.t.Context()) })
	return stderr, err
}

// holdRun holds the only run as another afm does until release.
func (pf *pipelineFixture) holdRun() (release func()) {
	pf.t.Helper()
	lock, err := implstate.TryLockRun(filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0]))
	if err != nil {
		pf.t.Fatal(err)
	}
	return func() { _ = lock.Close() }
}

// The packs of a flow are read for one run. When another start changes which run that is before this one chooses, the
// flow is read again: a new run gets the packs there are now, and the other run's record stays its own.
func TestTheRunChosenIsTheOneThePacksAreReadFor(t *testing.T) {
	for name, tc := range map[string]struct {
		withoutPacks bool // the first run began before the flow took a library
		isHeldFirst  bool // held while the flow is read and free after it; otherwise the other way round
		isFinished   bool // the other start runs to the end instead of holding the run
		want         []string
	}{
		"taken":                         {want: []string{"edited"}},
		"finished":                      {isFinished: true, want: []string{"first", "edited"}},
		"freed":                         {isHeldFirst: true, want: []string{"edited"}},
		"freed, it began without packs": {withoutPacks: true, isHeldFirst: true, want: []string{"edited"}},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPipelineFixture(t)
			lib := filepath.Join(pf.root, "stages")
			pf.writeLibraryStep(lib, "step", "first", "")
			pf.openGate()
			flowPath := pf.libraryFlow("use: ./stages")
			pf.write("plan.json", noPlanYet)
			if tc.withoutPacks {
				pf.write("flow.yaml", strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", "templates:\n  own: {description: Own, script: 'true'}\n", 1))
			}
			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
				t.Fatalf("first start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
			}
			first := filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0])
			record, _ := os.ReadFile(filepath.Join(first, stagepack.ProvenanceFile)) // none without packs
			pf.libraryFlow("use: ./stages")
			pf.writeLibraryStep(lib, "step", "edited", "")

			others := func() { t.Cleanup(pf.holdRun()) }
			switch {
			case tc.isFinished:
				others = func() {
					if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
						t.Fatalf("the other start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
					}
				}
			case tc.isHeldFirst:
				others = pf.holdRun()
			default:
			}
			if stderr, err := pf.runAfmBetween(others, flowPath); err != nil || len(pf.runDirs()) != 2 {
				t.Fatalf("%v, runs %v\n%s", err, pf.runDirs(), stderr)
			}

			got := pf.logLines()
			for i, line := range got {
				got[i] = line[strings.LastIndex(line, " ")+1:]
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("the added stages logged %q, want %q", got, tc.want)
			}
			if now, _ := os.ReadFile(filepath.Join(first, stagepack.ProvenanceFile)); string(now) != string(record) {
				t.Errorf("the record of the first run became\n%s\nwant\n%s", now, record)
			}
		})
	}
}

// A run another start began and left since the flow was read goes on with what it started with, not with the packs read
// here: with the packs it recorded, or with none.
func TestARunBegunMeanwhileKeepsItsPacks(t *testing.T) {
	const library = "templates_from:\n  - use: ./stages\n"
	const own = "templates:\n  step: {description: Own, script: echo own >> %s}\n"
	const packed = "  - {id: packed, use: ./stages/step}\n"
	for name, tc := range map[string]struct {
		templates string // of the flow this start reads
		begun     string // those of the flow the other run began with
		stages    string // added to both
		want      []string
	}{
		"a library on other packs":        {templates: library, begun: library, want: []string{"recorded"}},
		"a library when it began without": {templates: library, begun: own, want: []string{"own"}},
		"a stage from a pack on others":   {templates: own, begun: own, stages: packed, want: []string{"recorded", "own"}},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPipelineFixture(t)
			pf.openGate()
			lib := filepath.Join(pf.root, "stages")
			flowText := func(templates string) string {
				return strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", strings.Replace(templates, "%s", pf.log, 1), 1) + tc.stages
			}
			pf.writeLibraryStep(lib, "step", "read", "")
			flowPath := pf.write("flow.yaml", flowText(tc.templates))

			stderr, err := pf.runAfmBetween(func() {
				pf.writeLibraryStep(lib, "step", "recorded", "")
				pf.write("flow.yaml", flowText(tc.begun))
				pf.write("plan.json", noPlanYet)
				if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
					t.Fatalf("the other start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
				}
				pf.write("plan.json", `{"version": 1, "stages": [{"id": "added", "template": "step"}]}`)
			}, flowPath)
			if err != nil || len(pf.runDirs()) != 1 {
				t.Fatalf("%v, runs %v\n%s", err, pf.runDirs(), stderr)
			}
			got := pf.logLines()
			for i, line := range got {
				got[i] = line[strings.LastIndex(line, " ")+1:]
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("the stages logged %q, want %q", got, tc.want)
			}
			hasPacks := slices.Contains(tc.want, "recorded")
			for _, file := range []string{stagepack.ProvenanceFile, stagepack.ResolvedFile} {
				if _, err := os.Stat(filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0], file)); (err == nil) != hasPacks {
					t.Errorf("%s of the run: %v, want it only for a run that began with packs", file, err)
				}
			}
		})
	}
}

// runBeforeTheLibrary leaves a run to continue that began without templates, then adds a library to its flow and a plan
// that takes a stage from it.
func (pf *pipelineFixture) runBeforeTheLibrary() (flowPath string) {
	pf.t.Helper()
	pf.openGate()
	pf.writeLibraryStep(filepath.Join(pf.root, "stages"), "step", "library", "")
	pf.write("plan.json", noPlanYet)
	flowPath = pf.write("flow.yaml", strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", "", 1))
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
		pf.t.Fatalf("first start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	pf.libraryFlow("use: ./stages")
	return flowPath
}

// A run that began without templates gets none of a library the flow has taken since. When another start holds that run
// before this one opens it, a new run is prepared from the flow itself, library included.
func TestTheStartThatLosesARunWithoutTemplatesTakesTheLibrary(t *testing.T) {
	pf := newPipelineFixture(t)
	flowPath := pf.runBeforeTheLibrary()
	beforeFirstOpen(t, func() { t.Cleanup(pf.holdRun()) })

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 2 {
		t.Fatalf("second start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	pf.wantStepRuns(1, "library")
}

// The container of such a start creates nothing: the flow it was handed lacks the library a new run would take.
func TestDockerRunRefusesToStartWithoutTheRunItsLibraryIsLeftOutFor(t *testing.T) {
	h := newDockerHarness(t)
	h.configureDocker("")
	flowPath := h.runBeforeTheLibrary()
	h.beforeContainer = func() { t.Cleanup(h.holdRun()) }

	code, stdout, stderr := h.runAfm(flowPath)
	if out := stdout + stderr + h.output.String(); code == 0 || !strings.Contains(out, "run the command again") || len(h.runDirs()) != 1 {
		t.Errorf("code=%d, runs %v; want a refusal and no new run\n%s", code, h.runDirs(), out)
	}
}

// A run with templates that another start leaves behind is continued by a flow without any only once the start is
// prepared for them: their hooks are the run's.
func TestARunWithTemplatesBegunMeanwhileKeepsItsHooks(t *testing.T) {
	const plain = "name: library\nstages:\n  - {id: choose, script: 'true'}\n"
	t.Run("natively", func(t *testing.T) {
		pf := newPipelineFixture(t)
		flowPath := pf.write("flow.yaml", plain)
		beforeFirstOpen(t, func() { pf.runWithBake("script: 'true'", "script: 'true'") })

		if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
			t.Fatalf("code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
		}
		if got := pf.logLines(); !slices.Equal(got, []string{"added " + bakeHookSecret}) {
			t.Errorf("the hook logged %q, want that of the run's template", got)
		}
	})
	t.Run("in Docker", func(t *testing.T) {
		h := newDockerHarness(t)
		h.configureDocker("")
		flowPath := h.write("flow.yaml", plain)
		h.beforeContainer = func() {
			h.beforeContainer = nil
			h.runWithBake("script: 'true'", "script: 'true'")
			h.write("flow.yaml", plain)
		}

		code, stdout, stderr := h.runAfm(flowPath)
		if out := stdout + stderr + h.output.String(); code == 0 || !strings.Contains(out, "run the command again") {
			t.Errorf("code=%d, want a refusal: the container is not prepared for the templates\n%s", code, out)
		}
		if len(h.runDirs()) != 1 || len(h.logLines()) != 0 {
			t.Errorf("runs %v, hooks logged %q; want the run left as it was", h.runDirs(), h.logLines())
		}
	})
}

// runNotBegun leaves the run of a start of the library flow that stopped before it saved the run's definitions: whoever
// continues it brings its own.
func (pf *pipelineFixture) runNotBegun() (runDir string) {
	pf.t.Helper()
	pf.openGate()
	runDir = filepath.Join(pf.root, ".afm", "runs", "library-20260101-100000-abcd")
	writeTestFile(pf.t, filepath.Join(runDir, "events.jsonl"), "")
	return runDir
}

// The host prepares the container to continue a run that has saved no templates yet. Once another start has saved its own
// there, the container refuses the run, even with the same templates: hooks get their secrets by position.
func TestDockerRunRefusesARunThatSavedItsTemplatesMeanwhile(t *testing.T) {
	const script = "script: 'true'"
	for name, tc := range map[string]struct {
		other string // the variable the hook of the other start takes its secret from; empty for no other start
	}{"nobody took it": {}, "other templates": {other: "EDITED_TOKEN"}, "the same templates": {other: bakeHookVar}} {
		t.Run(name, func(t *testing.T) {
			h := newDockerHarness(t)
			h.configureDocker("")
			t.Setenv(bakeHookVar, bakeHookSecret)
			t.Setenv("EDITED_TOKEN", "edited")
			runDir := h.runNotBegun()
			h.write("plan.json", bakePlan)
			flowPath := h.write("flow.yaml", h.bakeFlow(script, bakeHookVar))
			h.beforeContainer = func() {
				h.beforeContainer = nil
				if tc.other == "" {
					return
				}
				h.write("plan.json", noPlanYet)
				h.write("flow.yaml", h.bakeFlow(script, tc.other))
				if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 1 {
					t.Fatalf("the other start: code=%d, runs %v\n%s%s%s", code, h.runDirs(), stdout, stderr, h.output.String())
				}
				h.write("plan.json", bakePlan)
			}

			code, stdout, stderr := h.runAfm(flowPath)
			out, got := stdout+stderr+h.output.String(), h.logLines()
			switch {
			case len(h.runDirs()) != 1:
				t.Errorf("runs %v, want the first one alone\n%s", h.runDirs(), out)
			case tc.other == "":
				if code != 0 || !slices.Equal(got, []string{"added " + bakeHookSecret}) {
					t.Errorf("code=%d, the hook logged %q; want the run continued\n%s", code, got, out)
				}
			case code == 0 || len(got) != 0 || !strings.Contains(out, "continue run "+filepath.Base(runDir)) || !strings.Contains(out, "run the command again"):
				t.Errorf("code=%d, the hook logged %q; want a refusal naming the run\n%s", code, got, out)
			default:
			}
		})
	}
}

// The stage packs of a start go into a run only with the templates of that start: a run that has saved the same templates,
// written in the flow itself, since this start read it goes on without packs.
func TestARunThatSavedTheSameTemplatesMeanwhileGetsNoPacks(t *testing.T) {
	pf := newPipelineFixture(t)
	runDir := pf.runNotBegun()
	pf.writeLibraryStep(filepath.Join(pf.root, "stages"), "step", "same", "")
	flowPath := pf.libraryFlow("use: ./stages")
	beforeFirstOpen(t, func() {
		snapshots, err := os.ReadDir(pf.snapshotsRoot())
		if err != nil || len(snapshots) != 1 {
			t.Fatalf("snapshots %v, %v; want the one of the pack", snapshots, err)
		}
		step := fmt.Sprintf("templates:\n  step: {name: Step, description: Logs a line, script: \"sh '%s/scripts/step.sh'\"}\n", filepath.Join(pf.snapshotsRoot(), snapshots[0].Name()))
		pf.write("flow.yaml", strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", step, 1))
		pf.write("plan.json", noPlanYet)
		if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
			t.Fatalf("the other start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
		}
		pf.libraryFlow("use: ./stages")
	})

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
		t.Fatalf("code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	pf.wantStepRuns(1, "same")
	for _, file := range []string{stagepack.ProvenanceFile, stagepack.ResolvedFile} {
		if _, err := os.Stat(filepath.Join(runDir, file)); !os.IsNotExist(err) {
			t.Errorf("%s of the run: %v, want none", file, err)
		}
	}
}

// Another start may record its packs and stop before it saves the run's definitions. This start then saves none either:
// its own would not fit that record. The next one continues the run on the recorded packs.
func TestARunThatRecordedItsPacksMeanwhileGetsNoOtherDefinitions(t *testing.T) {
	pf := newPipelineFixture(t)
	runDir := pf.runNotBegun()
	lib := filepath.Join(pf.root, "stages")
	pf.writeLibraryStep(lib, "step", "read", "")
	flowPath := pf.libraryFlow("use: ./stages")
	const registry = "graph_registry.json"
	beforeFirstOpen(t, func() {
		pf.writeLibraryStep(lib, "step", "recorded", "")
		pf.write("plan.json", noPlanYet)
		if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
			t.Fatalf("the other start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
		}
		pf.libraryFlow("use: ./stages")
		writeTestFile(t, filepath.Join(runDir, "events.jsonl"), "")
		for _, file := range []string{registry, "stage_templates~.json", "state.json"} {
			if err := os.Remove(filepath.Join(runDir, file)); err != nil {
				t.Fatal(err)
			}
		}
	})

	code, stdout, stderr := pf.runAfm(flowPath)
	if code == 0 || !strings.Contains(stderr, "run the command again") || len(pf.logLines()) != 0 {
		t.Fatalf("code=%d, the stages logged %q; want a refusal\n%s%s", code, pf.logLines(), stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(runDir, registry)); !os.IsNotExist(err) {
		t.Errorf("%s of the run: %v, want none", registry, err)
	}
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
		t.Fatalf("again: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	pf.wantStepRuns(1, "recorded")
}

// A flow that cannot be read stops the start with the reason, and nothing is created.
func TestAFlowThatCannotBeReadStopsTheStart(t *testing.T) {
	pf := newPipelineFixture(t)
	folder := filepath.Join(pf.root, "folder.yaml")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{folder: "is a directory", filepath.Join(pf.root, "missing.yaml"): "no such file"} {
		code, stdout, stderr := pf.runAfm(path)
		if code == 0 || !strings.Contains(stderr, "read flow file: ") || !strings.Contains(stderr, path) || !strings.Contains(stderr, want) || len(pf.runDirs()) != 0 {
			t.Errorf("code=%d, runs %v; want an error with %s and %q\n%s%s", code, pf.runDirs(), path, want, stdout, stderr)
		}
	}
}

// A flow with a pack and no templates starts beside a held run as well, on the pack there is now, whether the run is held
// from the start or taken before this start opens it.
func TestAFlowWithAPackStartsBesideAHeldRun(t *testing.T) {
	for name, isTakenLate := range map[string]bool{"held": false, "taken before it is opened": true} {
		t.Run(name, func(t *testing.T) {
			h := newDockerHarness(t)
			h.releaseAgents()
			// Its verify leaves the run one to continue; the gate of the pack is open from the start.
			unfinished := "  - {id: write, agents: [auto], command: " + harnessCommand + ", verify: {max_failures: 0, steps: [{run: test -f " + h.root + "/none}]}}\n"
			pack := filepath.Join(h.root, "packed")
			h.openGate()
			writeOpenableGate(t, pack, "v1")
			flowPath := h.write("flow.yaml", h.openableGateFlow("./packed", "hi", "")+unfinished)
			if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 1 {
				t.Fatalf("first start: code=%d, runs %v\n%s%s", code, h.runDirs(), stdout, stderr)
			}
			writeOpenableGate(t, pack, "v2")
			h.write("flow.yaml", h.openableGateFlow("./packed", "hi", ", extra: x")+unfinished)
			if isTakenLate {
				t.Setenv("AFM_USE_DOCKER", "0") // the run is opened in this process
				beforeFirstOpen(t, func() { t.Cleanup(h.holdRun()) })
			} else {
				t.Cleanup(h.holdRun())
			}

			if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 2 {
				t.Fatalf("second start: code=%d, runs %v\n%s%s", code, h.runDirs(), stdout, stderr)
			}
			if got := h.logLines(); !slices.Equal(got, []string{"v1 hi", "v2 hi"}) {
				t.Errorf("the gate ran %q, want the current pack in the new run", got)
			}
		})
	}
}

// A pipeline is prepared for the run it continues too: once another start holds that run, nothing is created on its
// package, which a new run would not take.
func TestPipelineCreatesNoRunOnThePackageOfARunItLost(t *testing.T) {
	pf := newPipelineFixture(t)
	t.Setenv(bakeHookVar, bakeHookSecret)
	pf.write("plan.json", noPlanYet)
	dir := pf.writePackage("tpkg", "library", map[string]string{"flow.yaml": pf.bakeFlow("script: 'true'", bakeHookVar)})
	if code, stdout, stderr := pf.runAfm("--pipeline", dir); code != 0 || len(pf.runDirs()) != 1 {
		t.Fatalf("first start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}

	_, err := pf.runAfmBetween(func() { t.Cleanup(pf.holdRun()) }, "--pipeline", dir)
	if err == nil || !strings.Contains(err.Error(), pf.runDirs()[0]) {
		t.Errorf("error = %v, want a refusal naming the run", err)
	}
	if len(pf.runDirs()) != 1 || len(pf.bindings()) != 1 {
		t.Errorf("runs %v with %d bindings, want the first one alone", pf.runDirs(), len(pf.bindings()))
	}
}

// A second preparation works with what the process already has: a flow from a pipe, which cannot be read twice, the
// identity a host knows this process by and the port it listens on.
func TestAStartPreparedAgainKeepsItsFlowAndIdentity(t *testing.T) {
	const script = "script: 'true'"
	pf := newPipelineFixture(t)
	flowPath, hold := pf.runWithBake(script, script)
	text, err := os.ReadFile(flowPath)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close() //nolint:errcheck
	if _, err := w.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	type process struct {
		instanceID string
		listener   *net.TCPListener
	}
	var seen []process
	executeCycle = func(ctx context.Context, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
		if seen = append(seen, process{opts.instanceID, opts.listener}); len(seen) == 1 {
			t.Cleanup(hold())
		}
		// Without a dashboard the cycle ends with the run.
		cfg.Server.Port, opts.listener = new(int), nil
		return executeFlow(ctx, f, cfg, hooks, opts)
	}
	t.Cleanup(func() { executeCycle = executeFlow })

	root := newRootCmd()
	root.SetArgs([]string{"run", "--dir", pf.root, "--listen-any-port", fmt.Sprintf("/dev/fd/%d", r.Fd())})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	_, stderr := captureOutput(t, func() { err = root.ExecuteContext(t.Context()) })
	if err != nil || len(pf.runDirs()) != 2 {
		t.Fatalf("%v, runs %v\n%s", err, pf.runDirs(), stderr)
	}
	if got := pf.logLines(); !slices.Equal(got, []string{"added edited"}) {
		t.Errorf("the hook logged %q, want that of the piped flow", got)
	}
	if len(seen) != 2 || seen[0] != seen[1] || seen[0].listener == nil {
		t.Errorf("the preparations had %+v, want two of one process", seen)
	}
}

// The container runs the flow the host has read: hooks get their secrets by position, so an edit made before the
// container starts must reach neither the templates nor the stages beside them.
func TestDockerRunTakesTheFlowTheHostPrepared(t *testing.T) {
	const stage = "agents: [auto]\n    command: " + harnessCommand
	otherHook := func(text string) string { // moves the secrets of the hooks after it
		hook := "\n    hooks:\n      - {id: first, events: [stage_finished], command: 'true', env: {TOKEN: \"env:EDITED_TOKEN\"}}\n    script: test"
		return strings.Replace(text, "\n    script: test", hook, 1)
	}
	for name, tc := range map[string]struct {
		isBegun bool     // there is a run to continue
		args    []string // of the start in question
	}{
		"a new run":             {},
		"a continued run":       {isBegun: true},
		"a new run with a task": {args: []string{"--task", "Bake."}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDockerHarness(t)
			h.configureDocker("")
			h.releaseAgents()
			t.Setenv(bakeHookVar, bakeHookSecret)
			t.Setenv("EDITED_TOKEN", "edited")
			prepared := h.bakeFlow(stage, bakeHookVar)
			flowPath := h.write("flow.yaml", prepared)
			if tc.isBegun {
				h.write("plan.json", noPlanYet)
				if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 1 {
					t.Fatalf("first start: code=%d, runs %v\n%s%s%s", code, h.runDirs(), stdout, stderr, h.output.String())
				}
			}
			h.write("plan.json", bakePlan)
			h.beforeContainer = func() { h.write("flow.yaml", otherHook(h.bakeFlow(stage, "EDITED_TOKEN"))) }

			if code, stdout, stderr := h.runAfm(append(tc.args, flowPath)...); code != 0 || len(h.runDirs()) != 1 {
				t.Fatalf("code=%d, runs %v\n%s%s%s", code, h.runDirs(), stdout, stderr, h.output.String())
			}
			if got := h.logLines(); !slices.Equal(got, []string{"added " + bakeHookSecret}) {
				t.Errorf("the hook logged %q, want that of the flow the host read", got)
			}
			kept, err := os.ReadFile(filepath.Join(h.root, ".afm", "runs", h.runDirs()[0], "stage_templates~.json"))
			if err != nil || !strings.Contains(string(kept), bakeHookVar) || strings.Contains(string(kept), "EDITED_TOKEN") {
				t.Errorf("the run keeps the templates %s, %v; want those the host read", kept, err)
			}
			if records, _ := os.ReadDir(launchRecordDir()); len(records) != 0 {
				t.Errorf("launch records left: %v", records)
			}
		})
	}
}

// Without templates the container may still continue a run held when the host looked: it is prepared for that run as well
// as for a new one beside it.
func TestDockerRunWithoutTemplatesIsPreparedForAHeldRunToo(t *testing.T) {
	for name, tc := range map[string]struct {
		isReleased bool
		runs       int
	}{"still held": {runs: 2}, "released meanwhile": {isReleased: true, runs: 1}} {
		t.Run(name, func(t *testing.T) {
			h := newDockerHarness(t)
			h.configureDocker("")
			h.releaseAgents()
			started, edited := filepath.Join(h.root, "started"), filepath.Join(h.root, "edited")
			writeCLISkill(t, started, "kneading")
			writeCLISkill(t, edited, "kneading")
			flowText := func(lib string) string {
				return "name: plain\nstages:\n  - {id: write, agents: [auto], command: " + harnessCommand + ", skills_dir: " + lib +
					", verify: {max_failures: 0, steps: [{run: test -f " + h.gate + "}]}}\n"
			}
			flowPath := h.write("flow.yaml", flowText(started))
			if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 1 {
				t.Fatalf("first start: code=%d, runs %v\n%s%s%s", code, h.runDirs(), stdout, stderr, h.output.String())
			}
			h.write("flow.yaml", flowText(edited))
			h.openGate()
			release := h.holdRun()
			if tc.isReleased {
				h.beforeContainer = release
			} else {
				defer release()
			}

			if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != tc.runs {
				t.Fatalf("code=%d, runs %v, want %d\n%s%s%s", code, h.runDirs(), tc.runs, stdout, stderr, h.output.String())
			}
			argv := h.lastCall().argv
			i := slices.IndexFunc(argv, func(arg string) bool { return strings.HasPrefix(arg, docker.SkillLibrariesEnvVar+"=") })
			if i < 0 || !strings.Contains(argv[i], started) || !strings.Contains(argv[i], edited) {
				t.Errorf("the host checked the skill libraries of argv[%d], want %s and %s:\n%v", i, started, edited, argv)
			}
			if !slices.ContainsFunc(h.runDirs(), func(run string) bool { return h.runState(run).Stages["write"].Status == "done" }) {
				t.Errorf("no run of %v has done its stage\n%s", h.runDirs(), h.output.String())
			}
		})
	}
}
