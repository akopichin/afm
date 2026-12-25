//go:build !windows

package main

import (
	"context"
	"fmt"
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
	"github.com/akopichin/afm/pkg/pipeline"
)

const (
	bakeHookVar    = "BAKE_HOOK_TOKEN" //nolint:gosec // name of a fake env var, not a credential
	bakeHookSecret = "bake-hook-secret"
)

// configureDocker writes the project configuration of the harness with extra lines added to the recipes.
func (h *dockerHarness) configureDocker(recipes string) {
	h.t.Helper()
	h.write(filepath.Join(".afm", "config.yaml"), harnessAgents+recipes+"  autoShim: true\n  image: "+harnessImage+"\n")
}

// The stage plans of bakeFlow, in plan.json. noPlanYet fails the stage that writes the plan, which leaves a run to continue.
const (
	bakePlan  = `{"version": 1, "stages": [{"id": "added", "template": "bake"}]}`
	noPlanYet = "{}"
)

// bakeFlow is a flow that adds the stage added from the template bake once plan.json is bakePlan. stage is what the
// template runs; its hook logs the stage and the secret in the variable token, which nothing else in the flow names.
func (pf *pipelineFixture) bakeFlow(stage, token string) string {
	pf.t.Helper()
	pf.openGate()
	template := "templates:\n  bake:\n    description: Bakes\n    " + stage + `
    hooks:
      - {id: told, events: [stage_finished], command: 'echo "$AFM_STAGE_ID $TOKEN" >> ` + pf.log + `', env: {TOKEN: "env:` + token + `"}}
`
	return strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", template, 1)
}

// The host prepares the container for what only a template needs, and the stage added from it gets it: the command and
// its secret, the skill library and the hook with a secret of its own.
func TestDockerRunPreparesWhatOnlyATemplateNeeds(t *testing.T) {
	h := newDockerHarness(t)
	t.Setenv(bakeHookVar, bakeHookSecret)
	h.configureDocker("")
	lib := filepath.Join(h.root, "lib")
	writeCLISkill(t, lib, "kneading")
	h.releaseAgents()
	h.write("plan.json", bakePlan)
	flowPath := h.write("flow.yaml", h.bakeFlow("agents: [auto]\n    command: "+harnessCommand+"\n    skills_dir: "+lib, bakeHookVar))

	code, stdout, stderr := h.runAfm(flowPath)
	if code != 0 {
		t.Fatalf("code=%d\n%s%s%s", code, stdout, stderr, h.output.String())
	}
	if agents := h.argvLines(); len(agents) != 1 || !strings.Contains(agents[0], "claude-sonnet-5-5") {
		t.Errorf("agents ran as %q, want one on the recipe of the template's command", agents)
	}
	call := h.lastCall()
	if got, _ := lookupEnv(call.env, config.SecretEnvVar(harnessCommand)); got != "recipe-secret-one" {
		t.Error("the container did not get the secret of the template's command")
	}
	if indexOf(call.argv, docker.SkillLibrariesEnvVar+"="+lib) < 0 {
		t.Errorf("argv lacks the template's skill library %s, checked by the host:\n%v", lib, call.argv)
	}
	if got := h.logLines(); !slices.Equal(got, []string{"added " + bakeHookSecret}) {
		t.Errorf("the hook of the template logged %q, want the added stage and the secret", got)
	}
	if strings.Contains(strings.Join(call.argv, "\n"), "-secret") {
		t.Error("a secret value reached docker argv")
	}
}

// A continued run is prepared for the templates it started with: an edit of the flow changes neither the hooks and the
// commands its stages will have nor what the start checks.
func TestAContinuedRunIsPreparedForItsOwnTemplates(t *testing.T) {
	// Its client cannot be a verify command.
	const noVerifier = `    oracle: {type: cursor, model: composer, auth: {from: "env:FAKE_RECIPE_TOKEN", to: "env:CURSOR_API_KEY"}}` + "\n"
	for name, isDocker := range map[string]bool{"natively": false, "in Docker": true} {
		t.Run(name, func(t *testing.T) {
			var pf *pipelineFixture
			stage, container, checkContainer := "script: 'true'", func() string { return "" }, func() {}
			unplanned := "" // a template no plan has used yet
			if isDocker {
				h := newDockerHarness(t)
				h.configureDocker(noVerifier)
				h.releaseAgents()
				pf, stage, container = h.pipelineFixture, "agents: [auto]\n    command: "+harnessCommand, h.output.String
				bare := filepath.Join(h.bin, "bare-agent") // has no recipe, so the host's binary is mounted
				if err := os.WriteFile(bare, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				unplanned = "  spare: {description: Spares, agents: [auto], command: bare-agent}\n"
				checkContainer = func() {
					call := h.lastCall()
					if got, _ := lookupEnv(call.env, config.SecretEnvVar(harnessCommand)); got != "recipe-secret-one" {
						t.Error("the container did not get the secret of a command of the run's own template")
					}
					if indexOf(call.argv, bare+":/usr/local/bin/bare-agent:ro") < 0 {
						t.Errorf("argv lacks the mount of a command of the run's own template:\n%v", call.argv)
					}
				}
			} else {
				pf = newPipelineFixture(t)
				writeTestFile(t, filepath.Join(pf.root, ".afm", "config.yaml"), "docker:\n  agents:\n"+noVerifier)
			}
			t.Setenv(bakeHookVar, bakeHookSecret)
			pf.write("plan.json", noPlanYet)
			flowPath := pf.write("flow.yaml", strings.Replace(pf.bakeFlow(stage, bakeHookVar), "templates:\n", "templates:\n"+unplanned, 1))
			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.logLines()) != 0 {
				t.Fatalf("first start: code=%d, log %q\n%s%s%s", code, pf.logLines(), stdout, stderr, container())
			}
			// A new run of this flow would be refused for its verify command and for its secret.
			pf.write("flow.yaml", pf.bakeFlow("agents: [auto]\n    verify: [{command: oracle}]", "NOT_SET_ANYWHERE"))
			pf.write("plan.json", bakePlan)
			t.Setenv(config.SecretEnvVar(harnessCommand), "") // the first start in Docker left it in this process

			code, stdout, stderr := pf.runAfm(flowPath)
			if code != 0 || len(pf.runDirs()) != 1 {
				t.Fatalf("continue: code=%d, runs %v\n%s%s%s", code, pf.runDirs(), stdout, stderr, container())
			}
			if got := pf.logLines(); !slices.Equal(got, []string{"added " + bakeHookSecret}) {
				t.Errorf("the hook logged %q, want that of the template the run started with\n%s", got, container())
			}
			checkContainer()
		})
	}
}

// The templates of a run and their hooks stay with it when the flow has none any more.
func TestAContinuedRunKeepsTheTemplatesTheFlowLost(t *testing.T) {
	pf := newPipelineFixture(t)
	flowPath, _ := pf.runWithBake("script: 'true'", "script: 'true'")
	pf.write("flow.yaml", "name: library\nstages:\n  - {id: choose, script: 'true'}\n")

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
		t.Fatalf("code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	if got := pf.logLines(); !slices.Equal(got, []string{"added " + bakeHookSecret}) {
		t.Errorf("the hook logged %q, want that of the template the run started with", got)
	}
}

// A run another afm holds is not continued, readable or not: the new run beside it has the templates the flow has now.
func TestARunBesideAHeldOneHasTheHooksOfTheFlow(t *testing.T) {
	for _, isReadable := range []bool{true, false} {
		t.Run(fmt.Sprintf("readable=%t", isReadable), func(t *testing.T) {
			pf := newPipelineFixture(t)
			t.Setenv(bakeHookVar, bakeHookSecret)
			t.Setenv("EDITED_TOKEN", "edited")
			pf.write("plan.json", noPlanYet)
			flowPath := pf.write("flow.yaml", pf.bakeFlow("script: 'true'", bakeHookVar))
			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 {
				t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
			}
			held := filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0])
			lock, err := implstate.TryLockRun(held)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close() //nolint:errcheck
			if !isReadable {
				writeTestFile(t, filepath.Join(held, "events.jsonl"), "broken\nbroken\n")
			}
			pf.write("flow.yaml", pf.bakeFlow("script: 'true'", "EDITED_TOKEN"))
			pf.write("plan.json", bakePlan)

			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 2 {
				t.Fatalf("second start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
			}
			if got := pf.logLines(); !slices.Equal(got, []string{"added edited"}) {
				t.Errorf("the hook logged %q, want that of the edited flow", got)
			}
		})
	}
}

// A run this afm cannot read stops a start with templates too: a new run would leave its work behind in silence.
func TestARunOfANewerVersionIsNotReplacedByANewOne(t *testing.T) {
	pf := newPipelineFixture(t)
	flowPath, _ := pf.runWithBake("script: 'true'", "script: 'true'")
	journal := filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0], "events.jsonl")
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	seq := strings.Count(string(data), "\n") + 1
	writeTestFile(t, journal, string(data)+fmt.Sprintf(`{"seq":%d,"kind":"from_a_newer_version"}`, seq)+"\n")

	code, stdout, stderr := pf.runAfm(flowPath)
	if code == 0 || !strings.Contains(stderr, "from_a_newer_version") || len(pf.runDirs()) != 1 {
		t.Errorf("code=%d, runs %v; want an error about the record and no new run\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
}

// runWithBake leaves a run to continue that began with stage as the template bake, then edits the template to edited, whose
// hook logs "edited" instead of the secret. hold holds the run as another afm does.
func (pf *pipelineFixture) runWithBake(stage, edited string) (flowPath string, hold func() (release func())) {
	pf.t.Helper()
	pf.t.Setenv(bakeHookVar, bakeHookSecret)
	pf.t.Setenv("EDITED_TOKEN", "edited")
	pf.write("plan.json", noPlanYet)
	flowPath = pf.write("flow.yaml", pf.bakeFlow(stage, bakeHookVar))
	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
		pf.t.Fatalf("first start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	pf.write("flow.yaml", pf.bakeFlow(edited, "EDITED_TOKEN"))
	pf.write("plan.json", bakePlan)
	runDir := filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0])
	return flowPath, func() func() {
		lock, err := implstate.TryLockRun(runDir)
		if err != nil {
			pf.t.Fatal(err)
		}
		return func() { _ = lock.Close() }
	}
}

// beforeFirstOpen runs others once a start is prepared and its run is not open yet; the starts others makes pass by.
func beforeFirstOpen(t *testing.T, others func()) {
	t.Helper()
	executeCycle = func(ctx context.Context, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
		once := others
		others = func() {}
		once()
		return executeFlow(ctx, f, cfg, hooks, opts)
	}
	t.Cleanup(func() { executeCycle = executeFlow })
}

// Two starts continue one run, and the other one takes it once this one is prepared: this one is prepared again and starts
// a run of its own, with the templates and the hooks the flow has now.
func TestTheStartThatLosesTheRunIsPreparedAgain(t *testing.T) {
	const script = "script: 'true'"
	for name, tc := range map[string]struct {
		isFinished bool   // the other start has run to the end; otherwise it still holds the run
		flow       string // replaces the edited flow
		want       []string
	}{
		"held":                         {want: []string{"added edited"}},
		"finished":                     {isFinished: true, want: []string{"added " + bakeHookSecret, "added edited"}},
		"held, the templates are gone": {flow: "name: library\nstages:\n  - {id: only, script: 'true'}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPipelineFixture(t)
			flowPath, hold := pf.runWithBake(script, script)
			if tc.flow != "" {
				pf.write("flow.yaml", tc.flow)
			}
			first := pf.runDirs()[0]
			otherStart := func() { t.Cleanup(hold()) }
			if tc.isFinished {
				otherStart = func() {
					if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
						t.Fatalf("the other start: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
					}
				}
			}
			beforeFirstOpen(t, otherStart)

			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 2 {
				t.Fatalf("code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
			}
			if got := pf.logLines(); !slices.Equal(got, tc.want) {
				t.Errorf("the hooks logged %q, want %q", got, tc.want)
			}
			for _, run := range pf.runDirs() {
				kept, _ := os.ReadFile(filepath.Join(pf.root, ".afm", "runs", run, "stage_templates~.json")) // none without templates
				if isFirst := run == first; strings.Contains(string(kept), bakeHookVar) != isFirst {
					t.Errorf("run %s, the first = %v, keeps the templates %s", run, isFirst, kept)
				}
			}
		})
	}
}

// The cycle after a continued run is a new run of the flow as it is now.
func TestRepeatAfterAContinuedRunTakesTheTemplatesOfTheFlow(t *testing.T) {
	const script = "script: 'true'"
	pf := newPipelineFixture(t)
	flowPath, _ := pf.runWithBake(script, script)
	pf.write("flow.yaml", "repeat: {max_cycles: 2}\n"+pf.bakeFlow(script, "EDITED_TOKEN"))

	if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 2 {
		t.Fatalf("code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
	}
	if got, want := pf.logLines(), []string{"added " + bakeHookSecret, "added edited"}; !slices.Equal(got, want) {
		t.Errorf("the hooks logged %q, want %q", got, want)
	}
}

// Beside a held run the container is prepared for a new run of the flow as it is now, and starts one even when the held
// run is free again by then: the container has nothing that run needs.
func TestDockerRunBesideAHeldOneIsPreparedForTheFlow(t *testing.T) {
	for name, isReleased := range map[string]bool{"still held": false, "released meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			h := newDockerHarness(t)
			h.configureDocker("")
			h.releaseAgents()
			lib := filepath.Join(h.root, "lib")
			writeCLISkill(t, lib, "kneading")
			stage := "agents: [auto]\n    command: " + harnessCommand
			flowPath, hold := h.runWithBake(stage, stage+"\n    skills_dir: "+lib)
			release := hold()
			if isReleased {
				h.beforeContainer = release
			} else {
				defer release()
			}

			if code, stdout, stderr := h.runAfm(flowPath); code != 0 || len(h.runDirs()) != 2 {
				t.Fatalf("code=%d, runs %v\n%s%s%s", code, h.runDirs(), stdout, stderr, h.output.String())
			}
			if argv := h.lastCall().argv; indexOf(argv, docker.SkillLibrariesEnvVar+"="+lib) < 0 {
				t.Errorf("argv lacks the skill library %s of the edited template:\n%v", lib, argv)
			}
			if got := h.logLines(); !slices.Equal(got, []string{"added edited"}) {
				t.Errorf("the hook logged %q, want that of the edited flow", got)
			}
		})
	}
}

// A container prepared for a run another afm has taken since starts nothing: its commands and secrets are of that run.
func TestDockerRunRefusesToStartWithoutTheRunItIsPreparedFor(t *testing.T) {
	h := newDockerHarness(t)
	h.configureDocker("")
	h.releaseAgents()
	stage := "agents: [auto]\n    command: " + harnessCommand
	flowPath, hold := h.runWithBake(stage, stage)
	h.beforeContainer = func() { t.Cleanup(hold()) }

	code, stdout, stderr := h.runAfm(flowPath)
	if out := stdout + stderr + h.output.String(); code == 0 || !strings.Contains(out, "continue run "+h.runDirs()[0]) || !strings.Contains(out, "run the command again") {
		t.Errorf("code=%d, want a refusal naming the run\n%s", code, out)
	}
	if len(h.runDirs()) != 1 || len(h.logLines()) != 0 {
		t.Errorf("runs %v, hooks logged %q; want nothing started", h.runDirs(), h.logLines())
	}
}

// Templates the flow got after the host prepared the container start nothing: it lacks their commands and secrets.
func TestDockerRunRefusesTemplatesTheHostHasNotSeen(t *testing.T) {
	h := newScriptDockerHarness(t)
	flowPath := h.write("flow.yaml", "name: library\nstages:\n  - {id: only, script: 'true'}\n")
	h.beforeContainer = func() { h.write("flow.yaml", h.ownStepFlow()) }

	code, stdout, stderr := h.runAfm(flowPath)
	if out := stdout + stderr + h.output.String(); code == 0 || !strings.Contains(out, "since the host prepared the container") {
		t.Errorf("code=%d, want a refusal of the container\n%s", code, out)
	}
	if runs := h.runDirs(); len(runs) != 0 {
		t.Errorf("runs %v, want nothing started", runs)
	}
}

// No host has prepared a container somebody started by hand (docker run -e AFM_IN_DOCKER=1): afm chooses the run there
// itself, and prepares again when another afm takes it.
func TestAContainerStartedByHandChoosesTheRunItself(t *testing.T) {
	const emptyPlan = `{"version": 1, "stages": []}`
	packFlow := func(pf *pipelineFixture) string {
		pf.writeLibraryStep(filepath.Join(pf.root, "stages"), "step", "own", "")
		noTemplates := strings.Replace(pf.libraryFlowText(""), "templates_from:\n  - \n", "", 1)
		return noTemplates + "  - id: packed\n    use: ./stages/step\n    depends_on: [chosen]\n"
	}
	for name, tc := range map[string]struct {
		flow   func(*pipelineFixture) string
		plan   string
		isLost bool // another afm takes the run to continue once this start is prepared
		runs   int
	}{
		"templates":                      {flow: (*pipelineFixture).ownStepFlow, plan: `{"version": 1, "stages": [{"id": "added", "template": "step"}]}`, runs: 1},
		"templates, the run is lost":     {flow: (*pipelineFixture).ownStepFlow, plan: `{"version": 1, "stages": [{"id": "added", "template": "step"}]}`, isLost: true, runs: 2},
		"a stage pack without templates": {flow: packFlow, plan: emptyPlan, runs: 1},
	} {
		t.Run(name, func(t *testing.T) {
			pf := newPackFixture(t)
			t.Setenv("AFM_IN_DOCKER", "1")
			pf.openGate()
			flowPath := pf.write("flow.yaml", tc.flow(pf))
			pf.write("plan.json", noPlanYet)
			if code, stdout, stderr := pf.runAfm(flowPath); code != 0 || len(pf.runDirs()) != 1 {
				t.Fatalf("a new run: code=%d, runs %v\n%s%s", code, pf.runDirs(), stdout, stderr)
			}
			pf.write("plan.json", tc.plan)
			if tc.isLost {
				beforeFirstOpen(t, func() {
					lock, err := implstate.TryLockRun(filepath.Join(pf.root, ".afm", "runs", pf.runDirs()[0]))
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = lock.Close() })
				})
			}

			code, stdout, stderr := pf.runAfm(flowPath)
			if code != 0 || len(pf.runDirs()) != tc.runs {
				t.Fatalf("the next start: code=%d, runs %v, want %d\n%s%s", code, pf.runDirs(), tc.runs, stdout, stderr)
			}
			if got := pf.logLines(); len(got) != 1 || !strings.HasSuffix(got[0], "own") {
				t.Errorf("the stages logged %q, want one line", got)
			}
		})
	}
}

// The next cycle of a continued run takes the flow as it is now, but the container was started for the templates of the
// run: a cycle that needs another command asks for a restart instead of failing at its stage.
func TestDockerRepeatAfterAContinuedRunNeedsARestartForAnEditedTemplate(t *testing.T) {
	h := newDockerHarness(t)
	h.configureDocker(`    other-writer: {type: claude, model: claude-haiku-5-5, auth: {from: "env:FAKE_RECIPE_TOKEN", to: "env:CLAUDE_CODE_OAUTH_TOKEN"}}
`)
	t.Setenv(bakeHookVar, bakeHookSecret)
	h.releaseAgents()
	flowText := func(command string) string {
		return "repeat: {max_cycles: 2}\n" + h.bakeFlow("agents: [auto]\n    command: "+command, bakeHookVar)
	}
	lib := filepath.Join(h.root, "lib")
	writeCLISkill(t, lib, "kneading")
	h.write("plan.json", noPlanYet)
	flowPath := h.write("flow.yaml", flowText(harnessCommand))
	if code, _, _ := h.runAfm(flowPath); code == 0 {
		t.Fatal("a repeated flow whose cycle failed must not exit 0")
	}
	h.write("flow.yaml", flowText("other-writer\n    skills_dir: "+lib))
	h.write("plan.json", bakePlan)

	code, stdout, stderr := h.runAfm(flowPath)
	if out := stdout + stderr + h.output.String(); code == 0 || !strings.Contains(out, "cycle 2 not started") || !strings.Contains(out, "agent commands, docker recipes") {
		t.Fatalf("code=%d, want a restart asked for before cycle 2\n%s", code, out)
	}
	if agents := h.argvLines(); len(agents) != 1 || !strings.Contains(agents[0], "claude-sonnet-5-5") {
		t.Errorf("agents ran as %q, want the one of the run's own template", agents)
	}
	if argv := h.lastCall().argv; indexOf(argv, docker.SkillLibrariesEnvVar+"="+lib) < 0 {
		t.Errorf("argv lacks the skill library %s of the next cycle, checked by the host:\n%v", lib, argv)
	}
}

// bakePackage writes a pipeline of bakeFlow with stage as its template and last appended to its stages. The agent of
// harnessCommand completes its stage at once.
func (pf *pipelineFixture) bakePackage(stage, last string) string {
	pf.t.Helper()
	bin := pf.t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, harnessCommand), []byte("#!/bin/sh\necho done > \"$AFM_STAGE_DIR/execution_summary.md\"\n"), 0o755); err != nil {
		pf.t.Fatal(err)
	}
	pf.t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	pf.t.Setenv(bakeHookVar, bakeHookSecret)
	return pf.writePackage("tpkg", "library", map[string]string{
		pipeline.ManifestFile: "schema_version: 2\nname: tpkg\nversion: 1\nentrypoint: flow.yaml\nagents: agents.yaml\n",
		"agents.yaml":         harnessAgents,
		"flow.yaml":           pf.bakeFlow(stage, bakeHookVar) + last,
	})
}

// A run whose insertion point is done adds no stage any more, so a continued start does not ask what its templates need.
func TestPipelineContinuesARunThatNeedsItsTemplatesNoMore(t *testing.T) {
	pf := newPipelineFixture(t)
	pf.write("plan.json", `{"version": 1, "stages": []}`)
	dir := pf.bakePackage("agents: [auto]\n    budget: {money: 5}\n    command: "+harnessCommand,
		"  - {id: last, depends_on: [chosen], agents: [auto], command: "+harnessCommand+", verify: {max_failures: 0, steps: [{run: 'false'}]}}\n")
	projectConfig := filepath.Join(pf.root, ".afm", "config.yaml")
	for _, rates := range []string{"claude-sonnet-5-5: {input: 1, output: 2, cache_read: 0.1, cache_write: 1.5}", ""} {
		writeTestFile(t, projectConfig, "pricing: {models: {"+rates+"}}\n")
		if code, stdout, stderr := pf.runAfm("--pipeline", dir); code != 0 || len(pf.runDirs()) != 1 {
			t.Fatalf("rates %q: code=%d, runs %v\n%s%s", rates, code, pf.runDirs(), stdout, stderr)
		}
		if stages := pf.runState(pf.runDirs()[0]).Stages; stages["chosen"].Status != "done" || stages["last"].Status != "failed" {
			t.Fatalf("rates %q: the point is %s and the last stage %s, want done and failed", rates, stages["chosen"].Status, stages["last"].Status)
		}
	}
}

// A client changed under an interactive stage that a plan added is told like one under a stage of the flow.
func TestPipelineTellsAClientChangeUnderAnAddedInteractiveStage(t *testing.T) {
	pf := newPipelineFixture(t)
	dir := pf.bakePackage("agents: [auto]\n    interactive: true\n    verify: {max_failures: 0, steps: [{run: 'false'}]}\n    command: "+harnessCommand, "")
	pf.write("plan.json", bakePlan)
	// A stage is interactive only with a dashboard; --exit-on-fail ends both starts at the failed stage.
	writeTestFile(t, filepath.Join(pf.root, ".afm", "config.yaml"), "server: {open_browser: false}\n")
	args := []string{"--pipeline", dir, fmt.Sprintf("--port=%d", freeLoopbackPort(t)), "--exit-on-fail"}
	if code, stdout, stderr := pf.runAfm(args...); code != 1 || strings.Contains(stdout, "changed client") {
		t.Fatalf("first start: code=%d\n%s%s", code, stdout, stderr)
	}
	if got := string(pf.runState(pf.runDirs()[0]).Stages["added"].Status); got != "failed" {
		t.Fatalf("the added stage is %s, want failed", got)
	}
	options := pf.write("options.yaml", "docker:\n  agents:\n    tpkg-writer: {type: codex, model: gpt-6-sol}\n")
	_, stdout, stderr := pf.runAfm(append(args, "--pipeline-options", options)...)
	if want := `interactive stage "added": command ` + harnessCommand + " changed client from claude to codex"; strings.Count(stdout+stderr, want) != 1 {
		t.Errorf("want one notice %q:\n%s%s", want, stdout, stderr)
	}
}
