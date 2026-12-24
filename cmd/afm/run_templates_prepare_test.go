//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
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
