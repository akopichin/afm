package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/flow"
)

// validatePlannedFlow has two insertion points; settings goes above the stages and template is the template work.
func validatePlannedFlow(settings, template string) string {
	return "name: planned\n" + settings + "templates:\n  work: " + template + `
stages:
  - {id: pick, script: "true"}
  - {id: many, depends_on: [pick], stages_from: pick/out/many.json, max_stages: 3}
  - {id: few, depends_on: [pick], stages_from: pick/few.json, max_stages: 1}
`
}

// Validate refuses the templates engine Open refuses, by the same words, and no others.
func TestValidateFlowFile_TemplatesMatchEngineOpen(t *testing.T) {
	const (
		runMoney = "budget: {money: 5}\n"
		money    = "budget: {money: 5}"
		profiles = "collaboration:\n  profiles:\n    qa: {command: claude, instructions: Review.}\n    unpriced: {command: bcmd, instructions: Review.}\n"
	)
	for name, tc := range map[string]struct {
		config, flow string
		want         string // of the refusal; empty for none
	}{
		"a template that needs nothing":    {flow: validatePlannedFlow("", "{description: Works, script: 'true'}")},
		"a helper with a known profile":    {config: profiles, flow: validatePlannedFlow("", "{description: Works, agents: [auto], assistants: qa}")},
		"an unknown helper profile":        {flow: validatePlannedFlow("", "{description: Works, agents: [auto], assistants: ghost}"), want: `stage "templates/work": unknown assistant profile "ghost"`},
		"money without rates":              {config: budgetParityRecipes, flow: validatePlannedFlow("", "{description: Works, agents: [auto], command: bcmd, "+money+"}"), want: "money budget of stage:templates/work needs explicit rates"},
		"money of the run without rates":   {config: budgetParityRecipes, flow: validatePlannedFlow(runMoney, "{description: Works, agents: [auto], command: bcmd}"), want: "money budget of run needs explicit rates"},
		"money of a helper without rates":  {config: budgetParityRecipes + profiles, flow: validatePlannedFlow("", "{description: Works, agents: [auto], assistants: [{profile: unpriced, "+money+"}]}"), want: "templates/work"},
		"money with rates":                 {config: budgetParityRecipes + budgetParityRates, flow: validatePlannedFlow(runMoney, "{description: Works, agents: [auto], command: bcmd}")},
		"money over points and no agent":   {config: budgetParityRecipes + "client: {command: bcmd}\n", flow: validatePlannedFlow(runMoney, "{description: Works, script: 'true'}")},
		"money of a template nothing uses": {config: budgetParityRecipes, flow: "name: unused\ntemplates:\n  work: {agents: [auto], command: bcmd, " + money + "}\nstages:\n  - {id: a, script: 'true'}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			writeValidateConfig(t, tc.config)
			t.Setenv("AFM_SIDEAGENT", "0")
			t.Setenv("AFM_IN_DOCKER", "")
			t.Setenv("AFM_TEST_TOKEN", "x")
			useTestTempDir(t)
			path := writeTestFlow(t, tc.flow)

			_, _, validateErr := validateFlowFile(t.Context(), path, nil)
			openErr := openBudgetRun(t, path)

			if tc.want == "" {
				if validateErr != nil || openErr != nil {
					t.Fatalf("validate = %v, Open = %v; want both to pass", validateErr, openErr)
				}
				return
			}
			for who, err := range map[string]error{"validate": validateErr, "Open": openErr} {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s = %v, want %q", who, err, tc.want)
				}
			}
		})
	}
}

// A template whose verify command cannot give a verdict is refused as afm run refuses it; a stage is left to the run.
func TestValidateFlowFile_TemplateVerifyMatchesRun(t *testing.T) {
	writeValidateConfig(t, `docker:
  agents:
    oracle: {type: cursor, model: composer, auth: {from: "env:AFM_TEST_TOKEN", to: "env:CURSOR_API_KEY"}}
`)
	useTestTempDir(t)
	const refusal = `verify[1]: command "oracle" cannot act as a verify adapter`
	path := writeTestFlow(t, validatePlannedFlow("", "{description: Works, agents: [auto], verify: [{command: oracle}]}"))

	_, _, validateErr := validateFlowFile(t.Context(), path, nil)
	cmd := newRunCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs([]string{path, "--port=0"})
	runErr := cmd.ExecuteContext(t.Context())

	for who, err := range map[string]error{"validate": validateErr, "run": runErr} {
		if err == nil || !strings.Contains(err.Error(), `verify: stage "templates/work": `+refusal) {
			t.Errorf("%s = %v, want the template refused", who, err)
		}
	}
	stage := writeTestFlow(t, "name: f\ntemplates:\n  work: {description: Works, script: 'true'}\nstages:\n  - {id: a, agents: [auto], verify: [{command: oracle}]}\n")
	if _, _, err := validateFlowFile(t.Context(), stage, nil); err != nil {
		t.Errorf("validate of the same step on a stage = %v, want none", err)
	}
}

// The verdict counts the templates, and helpers of a template are warned about like those of a stage.
func TestValidateFlowFile_VerdictOnTemplates(t *testing.T) {
	writeValidateConfig(t, "collaboration: {enabled: false}\n")
	path := writeTestFlow(t, validatePlannedFlow("", "{description: Works, agents: [auto], assistants: qa}"))
	var msg string
	var err error
	stderr := captureStderr(t, func() { _, msg, err = validateFlowFile(t.Context(), path, nil) })
	if want := `OK: "planned" — 3 stage(s), 1 template(s), valid`; err != nil || msg != want {
		t.Errorf("verdict = %q, %v; want %q", msg, err, want)
	}
	if strings.Count(stderr, "warning: ") != 1 || !strings.Contains(stderr, `stage "templates/work"`) || !strings.Contains(stderr, "collaboration is disabled") {
		t.Errorf("stderr = %q, want one warning: the helpers of the template are not attached", stderr)
	}
}

func TestValidateFlowFile_PreCompletionHelperOnPlanningOnlyTemplateNamesTrigger(t *testing.T) {
	path := writeTestFlow(t, validatePlannedFlow("", "{agents: [planning], assistants: {profile: qa, trigger: pre_completion}}"))
	_, _, err := validateFlowFile(t.Context(), path, nil)
	if err == nil || !strings.Contains(err.Error(), "templates/work") || !strings.Contains(err.Error(), `helper trigger "pre_completion"`) {
		t.Fatalf("validateFlowFile = %v, want an error naming the template and the trigger", err)
	}
}

// Without templates no stage can be planned, so only an empty plan would ever pass.
func TestValidateFlowFile_InsertionPointWithoutTemplatesWarns(t *testing.T) {
	path := writeTestFlow(t, "name: f\nstages:\n  - {id: pick, script: 'true'}\n  - {id: point, depends_on: [pick], stages_from: pick/s.json}\n")
	var err error
	stderr := captureStderr(t, func() { _, _, err = validateFlowFile(t.Context(), path, nil) })
	if err != nil || strings.Count(stderr, "warning: ") != 1 || !strings.Contains(stderr, `insertion point "point"`) || !strings.Contains(stderr, "no templates") {
		t.Fatalf("validateFlowFile = %v, stderr = %q; want one warning about the point", err, stderr)
	}
}

// runValidate runs afm validate with a stage plan written to file under a directory of its own.
func runValidate(t *testing.T, flowText, file, plan string, flags ...string) (stdout string, err error) {
	t.Helper()
	planPath := filepath.Join(t.TempDir(), file)
	if err := os.MkdirAll(filepath.Dir(planPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd := newValidateCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{writeTestFlow(t, flowText), "--stage-plan", planPath}, flags...))
	err = cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func stagePlanOf(ids ...string) string {
	stages := make([]string, len(ids))
	for i, id := range ids {
		stages[i] = `{"id": "` + id + `", "template": "work"}`
	}
	return `{"version": 1, "stages": [` + strings.Join(stages, ", ") + `]}`
}

// The plan is checked for the insertion point that reads a file of this path; with none such it has to fit any point.
func TestValidateStagePlan_LimitOfTheInsertionPoint(t *testing.T) {
	planned := validatePlannedFlow("", "{description: Works, script: 'true'}")
	onePoint := strings.Replace(planned, "  - {id: few, depends_on: [pick], stages_from: pick/few.json, max_stages: 1}\n", "", 1)
	for name, tc := range map[string]struct {
		flow, file, plan string
		want             string // of the verdict
		wantErr          string
	}{
		"the file of a point":             {flow: planned, file: "run/pick/out/many.json", plan: stagePlanOf("a", "b"), want: `2 stage(s) for insertion point "many", valid`},
		"over the limit of its point":     {flow: planned, file: "run/pick/few.json", plan: stagePlanOf("a", "b"), wantErr: `insertion point "few"`},
		"a name that only ends alike":     {flow: planned, file: "run/toothpick/out/many.json", plan: stagePlanOf("a", "b"), wantErr: `insertion point "few"`},
		"any file, within every limit":    {flow: planned, file: "draft.json", plan: stagePlanOf("a"), want: `1 stage(s) for insertion point "few", valid`},
		"any file, over the lowest limit": {flow: planned, file: "draft.json", plan: stagePlanOf("a", "b"), wantErr: "the limit is 1"},
		"any file of the only point":      {flow: onePoint, file: "draft.json", plan: stagePlanOf("a", "b", "c"), want: `3 stage(s) for insertion point "many", valid`},
		"a file of the size limit":        {flow: planned, file: "draft.json", plan: stagePlanOf("a") + strings.Repeat(" ", flow.MaxStagePlanBytes-len(stagePlanOf("a"))), want: "1 stage(s)"},
		"an empty plan":                   {flow: planned, file: "draft.json", plan: stagePlanOf(), want: "0 stage(s)"},
	} {
		t.Run(name, func(t *testing.T) {
			writeValidateConfig(t, "")
			out, err := runValidate(t, tc.flow, tc.file, tc.plan)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || !strings.Contains(out, `OK: "planned"`) || !strings.Contains(out, tc.want) {
				t.Fatalf("output %q, %v; want the verdict on the flow and %q", out, err, tc.want)
			}
		})
	}
}

// Of two points whose files end the same, the one with the longer path reads the plan, in either order of the points.
func TestValidateStagePlan_NestedPathsOfInsertionPoints(t *testing.T) {
	const (
		outer = "  - {id: outer, depends_on: [build], stages_from: build/plan.json, max_stages: 3}\n"
		inner = "  - {id: inner, depends_on: [select], stages_from: select/build/plan.json, max_stages: 1}\n"
	)
	for _, points := range []string{outer + inner, inner + outer} {
		writeValidateConfig(t, "")
		nested := "name: nested\ntemplates:\n  work: {description: Works, script: 'true'}\nstages:\n  - {id: build, script: 'true'}\n  - {id: select, script: 'true'}\n" + points
		if _, err := runValidate(t, nested, "run/select/build/plan.json", stagePlanOf("a", "b")); err == nil || !strings.Contains(err.Error(), `insertion point "inner"`) {
			t.Errorf("points %q: error = %v, want the limit of inner", points, err)
		}
		if out, err := runValidate(t, nested, "run/build/plan.json", stagePlanOf("a", "b")); err != nil || !strings.Contains(out, `insertion point "outer"`) {
			t.Errorf("points %q: output %q, %v; want the plan valid for outer", points, out, err)
		}
	}
}

// A file of any size takes no more memory than the limit.
func TestReadStagePlan_StopsAtTheLimit(t *testing.T) {
	file := strings.NewReader(strings.Repeat(" ", 4*flow.MaxStagePlanBytes))
	if _, err := readStagePlan(file); err == nil || file.Len() < 2*flow.MaxStagePlanBytes {
		t.Errorf("error = %v with %d bytes left unread, want a refusal at the limit", err, file.Len())
	}
}

// Every mistake of the plan is named at once, with the file: ids of the flow are taken, templates are the flow's.
func TestValidateStagePlan_NamesEveryMistake(t *testing.T) {
	writeValidateConfig(t, "")
	planned := validatePlannedFlow("", "{description: Works, script: 'true'}")
	plan := `{"version": 1, "stages": [{"id": "Pick", "template": "work"}, {"id": "b", "template": "ghost", "depends_on": ["nobody"]}]}`
	out, err := runValidate(t, planned, "pick/out/many.json", plan)
	if err == nil || out != "" {
		t.Fatalf("output %q, error %v; want a refusal and no verdict", out, err)
	}
	for _, want := range []string{"many.json", `"Pick"`, `"pick"`, "ghost", "nobody"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestValidateStagePlan_RefusedRequests(t *testing.T) {
	planned := validatePlannedFlow("", "{description: Works, script: 'true'}")
	for name, tc := range map[string]struct {
		flow, plan string
		flags      []string
		want       string
	}{
		"a flow without points":      {flow: "name: f\nstages:\n  - {id: a, script: 'true'}\n", plan: stagePlanOf(), want: "no insertion point"},
		"an invalid flow":            {flow: "name: f\nstages:\n  - {id: a, script: 'true', depends_on: [nobody]}\n", plan: stagePlanOf(), want: "invalid flow.yaml"},
		"a file over the size limit": {flow: planned, plan: stagePlanOf() + strings.Repeat(" ", flow.MaxStagePlanBytes), want: "is larger than 262144 bytes"},
		"together with the flow":     {flow: planned, plan: stagePlanOf(), flags: []string{"--show-resolved"}, want: "show-resolved"},
		"no file":                    {flow: planned, plan: stagePlanOf(), flags: []string{"--stage-plan", "nowhere.json"}, want: "nowhere.json"},
	} {
		t.Run(name, func(t *testing.T) {
			writeValidateConfig(t, "")
			if out, err := runValidate(t, tc.flow, "draft.json", tc.plan, tc.flags...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("output %q, error %v; want an error with %q", out, err, tc.want)
			}
		})
	}
}
