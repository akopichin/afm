package flow_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/internal/budgetparity"
)

// plannedFlow has one template and one insertion point; %s adds keys to the point.
const plannedFlow = `
name: planned
max_parallel_total: 4
templates:
  bake:
    name: Bake
    description: Bakes one cake
    agents: [auto]
    prompt: Bake it.
stages:
  - {id: pick, agents: [auto]}
  - id: cakes
    name: Cakes
    depends_on: [pick]
    stages_from: pick/out/cakes.json
    max_stages: 8
  - {id: serve, agents: [auto], depends_on: [cakes]}
`

func parseFlow(t *testing.T, doc string) *flow.Flow {
	t.Helper()
	f, err := flow.ParseFile(writeTemp(t, doc))
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	return f
}

func TestParseTemplatesAndInsertionPoint(t *testing.T) {
	f := parseFlow(t, plannedFlow)

	if f.MaxParallelTotal != 4 {
		t.Errorf("MaxParallelTotal = %d, want 4", f.MaxParallelTotal)
	}
	if got := f.Templates["bake"]; got.Prompt != "Bake it." || got.Description != "Bakes one cake" || got.ID != "" {
		t.Errorf("template = %+v", got)
	}
	point := f.Stages[1]
	if !point.IsInsertionPoint() || f.Stages[0].IsInsertionPoint() {
		t.Error("only the stage with stages_from is an insertion point")
	}
	if author, file := point.StagePlanFile(); author != "pick" || file != "out/cakes.json" {
		t.Errorf("StagePlanFile = %q, %q", author, file)
	}
	if got := point.StagePlanLimit(); got != 8 {
		t.Errorf("StagePlanLimit = %d, want 8", got)
	}
	point.MaxStages = 0
	if got := point.StagePlanLimit(); got != 20 {
		t.Errorf("default StagePlanLimit = %d, want 20", got)
	}
}

// Every document gets the same verdict from the parser and the flow schema.
func TestTemplatesAndPointsSchemaParity(t *testing.T) {
	const (
		templates = "templates:\n  t: {agents: [auto]}\n"
		author    = "  - {id: a, agents: [auto]}\n"
		head      = "name: f\n" + templates + "stages:\n" + author
		point     = "  - {id: p, depends_on: [a], stages_from: a/s.json"
	)
	template := func(fields string) string {
		return "name: f\ntemplates:\n  t: {" + fields + "}\nstages:\n" + author + point + "}\n"
	}
	cases := []struct {
		name, doc string
		err       string // empty: accepted
	}{
		{"point", head + point + "}\n", ""},
		{"point with a name and a limit", head + point + ", name: P, max_stages: 3}\n", ""},
		{"zero limit is the default", head + point + ", max_stages: 0}\n", ""},
		{"two points of one author", head + point + "}\n  - {id: q, depends_on: [a], stages_from: a/other.json}\n", ""},
		{"point without a template", "name: f\nstages:\n" + author + point + "}\n", ""},
		{"negative limit", head + point + ", max_stages: -1}\n", "max_stages must not be negative"},
		{"limit without a point", head + "  - {id: p, agents: [auto], max_stages: 3}\n", "max_stages needs stages_from"},
		{"point with an agent", head + point + ", agents: [auto]}\n", "stages_from cannot be combined with agents"},
		{"point with a script", head + point + ", script: echo}\n", "stages_from cannot be combined with script"},
		{"point with a description", head + point + ", description: d}\n", "stages_from cannot be combined with description"},
		{"point with a budget", head + point + ", budget: {tokens: 1k}}\n", "stages_from cannot be combined with budget"},
		{"point with a hook", head + point + ", hooks: [{id: h, events: all, command: c}]}\n", "stages_from cannot be combined with hooks"},
		{"point without a file", head + "  - {id: p, depends_on: [a], stages_from: a}\n", "<stage id>/<file"},
		{"point with an empty file", head + "  - {id: p, depends_on: [a], stages_from: a/}\n", "<stage id>/<file"},
		{"point with an absolute path", head + "  - {id: p, depends_on: [a], stages_from: /a/s.json}\n", "<stage id>/<file"},
		{"point leaving the stage directory", head + "  - {id: p, depends_on: [a], stages_from: a/../b/s.json}\n", "<stage id>/<file"},
		{"point with a dot segment", head + "  - {id: p, depends_on: [a], stages_from: a/./s.json}\n", "<stage id>/<file"},
		{"point with a doubled slash", head + "  - {id: p, depends_on: [a], stages_from: a//s.json}\n", "<stage id>/<file"},
		{"point without depends_on", head + "  - {id: p, stages_from: a/s.json}\n", `needs stage "a" in depends_on`},
		{"empty stages_from", head + "  - {id: p, depends_on: [a], stages_from: \"\"}\n", "<stage id>/<file"},
		{"empty stages_from next to an agent", head + "  - {id: p, agents: [auto], stages_from: \"\"}\n", "stages_from cannot be combined with agents"},
		{"null stages_from", head + "  - {id: p, depends_on: [a], stages_from: null}\n", "<stage id>/<file"},
		{"point with a false field", head + point + ", interactive: false}\n", "stages_from cannot be combined with interactive"},
		{"point with an empty field", head + point + ", prompt: \"\"}\n", "stages_from cannot be combined with prompt"},
		{"point with an unknown field", head + point + ", max_stage: 3, foo: 1}\n", "stages_from cannot be combined with foo, max_stage"},
		{"point with a merged field", head + point + ", <<: {interactive: false}}\n", "stages_from cannot be combined with interactive"},
		{"fractional limit", head + point + ", max_stages: 0.5}\n", `stage "p": max_stages: expected an integer, got "0.5"`},
		{"negative fractional limit", head + point + ", max_stages: -0.5}\n", `max_stages: expected an integer, got "-0.5"`},
		{"limit of a point named through an alias", "name: &n p\n" + templates + "stages:\n" + author + "  - {id: *n, depends_on: [a], stages_from: a/s.json, max_stages: -1}\n", `stage "p": max_stages must not be negative`},
		{"null limit", head + point + ", max_stages: null}\n", "max_stages: expected an integer"},
		{"limit written as a float", head + point + ", max_stages: 3.0}\n", ""},
		{"zero limit without a point", head + "  - {id: p, agents: [auto], max_stages: 0}\n", "max_stages needs stages_from"},
		{"template without an agent", template("prompt: x"), `stage "templates/t": must have planning agent`},
		{"template with an id", template("agents: [auto], id: x"), `stage "templates/t": a template cannot set id`},
		{"template with depends_on", template("agents: [auto], depends_on: [a]"), "a template cannot set depends_on"},
		{"template with inputs", template("agents: [auto], inputs: [a.x]"), "a template cannot set inputs"},
		{"template with a plan", template("plan: p.md"), "a template cannot set plan"},
		{"template with eager_planning", template("agents: [planning], eager_planning: true"), "a template cannot set eager_planning"},
		{"template as an insertion point", template("stages_from: a/s.json"), "a template cannot set stages_from"},
		{"template with max_stages", template("agents: [auto], max_stages: 2"), "a template cannot set max_stages"},
		{"template with a false field of a stage", template("agents: [auto], eager_planning: false"), "a template cannot set eager_planning"},
		{"template with empty fields of a stage", template("agents: [auto], plan: \"\", id: \"\", depends_on: []"), "a template cannot set id, depends_on, plan"},
		{"template with a merged field of a stage", template("agents: [auto], <<: {max_stages: 0}"), "a template cannot set max_stages"},
		{"template mixing script and agents", template("agents: [auto], script: echo"), `stage "templates/t": "script" cannot be combined with agents`},
		{"template with a bad verify step", template("agents: [auto], verify: {run: x, command: y}"), `stage "templates/t": verify[1]`},
		{"template with a null budget", template("agents: [auto], budget: null"), `stage "templates/t": budget must not be null`},
		{"template with null skills", template("agents: [auto], skills: null"), `stage "templates/t": skills must not be empty or null`},
		{"template reflecting without memory", template("agents: [auto], reflect: {file: x.md}"), `stage "templates/t": reflect requires memory.path`},
		{"template with a button without a prompt", template("agents: [auto], buttons: {B: \"\"}"), `stage "templates/t": button "B" has empty prompt`},
		{"template without a name", "name: f\ntemplates: {\" \": {agents: [auto]}}\nstages:\n" + author, "template name must not be empty"},
		{"null templates", "name: f\ntemplates:\nstages:\n" + author, "templates must be an object"},
		{"templates as a list", "name: f\ntemplates: [{agents: [auto]}]\nstages:\n" + author, "cannot unmarshal"},
		{"empty templates", "name: f\ntemplates: {}\nstages:\n" + author, ""},
		{"negative total limit", "name: f\nmax_parallel_total: -1\nstages:\n" + author, "max_parallel_total must not be negative"},
		{"fractional total limit", "name: f\nmax_parallel_total: 0.5\nstages:\n" + author, `max_parallel_total: expected an integer, got "0.5"`},
		{"negative fractional total limit", "name: f\nmax_parallel_total: -0.5\nstages:\n" + author, `max_parallel_total: expected an integer, got "-0.5"`},
		{"fractional total limit behind an alias", "name: f\ndescription: &n 0.5\nmax_parallel_total: *n\nstages:\n" + author, `expected an integer, got "0.5"`},
		{"null total limit", "name: f\nmax_parallel_total:\nstages:\n" + author, "max_parallel_total: expected an integer"},
		{"total limit written as a float", "name: f\nmax_parallel_total: 4.0\nstages:\n" + author, ""},
		{"zero total limit", "name: f\nmax_parallel_total: 0\nstages:\n" + author, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := flow.ParseFile(writeTemp(t, tc.doc))
			assertError(t, err, tc.err)
			if got, want := budgetparity.SchemaAccepts(t, flowSchema, tc.doc), tc.err == ""; got != want {
				t.Errorf("schema accepts = %v, want %v", got, want)
			}
		})
	}
}

// assertError checks that err holds want, or is nil when want is empty.
func assertError(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want one with %q", err, want)
	}
}

// What only the links between stages decide is out of the schema's reach.
func TestValidateLinksOfInsertionPoints(t *testing.T) {
	const head = "name: f\ntemplates:\n  t: {agents: [auto], hooks: [{id: h, events: all, command: c}]}\nstages:\n  - {id: a, agents: [auto]}\n"
	const point = "  - {id: p, depends_on: [a], stages_from: a/s.json}\n"
	cases := []struct{ name, doc, err string }{
		{"author missing from depends_on", head + "  - {id: b, agents: [auto]}\n  - {id: p, depends_on: [b], stages_from: a/s.json}\n", `stage "p": stages_from "a/s.json" needs stage "a" in depends_on`},
		{"author is a point", head + point + "  - {id: q, depends_on: [p], stages_from: p/s.json}\n", `stage "q": stages_from "p/s.json" names insertion point "p", which writes no files`},
		{"two points share a file", head + point + "  - {id: q, depends_on: [a], stages_from: a/s.json}\n", `stage "q": stages_from "a/s.json" is already read by stage "p"`},
		{"two points share a file in another letter case", head + point + "  - {id: q, depends_on: [a], stages_from: a/S.json}\n", `stage "q": stages_from "a/S.json" is already read by stage "p"`},
		{"input from a point", head + point + "  - {id: z, agents: [auto], depends_on: [p], inputs: [p.report]}\n", `stage "z": input ref "p.report" references insertion point "p", which has no artifacts`},
		{"hook id shared with a template", head + "  - {id: z, agents: [auto], hooks: [{id: h, events: all, command: c}]}\n", `duplicate hook id "h"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := flow.ParseFile(writeTemp(t, tc.doc))
			assertError(t, err, tc.err)
		})
	}
}

// Every rule of a stage holds for a template too: a stage made from it would break the rule in the middle of a run.
func TestValidateTemplateLikeStage(t *testing.T) {
	cases := []struct{ template, err string }{
		{"agents: [auto, planning]", `"auto" must be the only agent`},
		{"agents: [auto], command: x, script: echo", `"script" cannot be combined with agents`},
		{"agents: [auto], pre_completion: {max_failures: -1}", "pre_completion.max_failures must be non-negative"},
		{"agents: [planning], verify: \"true\"", "verify requires an execution stage"},
		{"script: echo, buttons: {B: go}", `"buttons" cannot be combined with script`},
		{"agents: [auto], assistants: [qa, qa]", `duplicate assistant profile "qa"`},
		{"agents: [auto], artifacts: [{name: r, path: a}, {name: r, path: b}]", `duplicate artifact name "r"`},
		{"agents: [auto], reflect: {file: ../x.md}", "must be a local relative path"},
		{"agents: [auto], hooks: [{id: h, events: [flow_started], command: c}]", `flow-level event "flow_started"`},
	}
	for _, tc := range cases {
		t.Run(tc.template, func(t *testing.T) {
			_, err := flow.ParseFile(writeTemp(t, "name: f\nmemory: {path: m}\ntemplates:\n  t: {"+tc.template+"}\nstages:\n  - {id: a, agents: [auto]}\n"))
			assertError(t, err, tc.err)
			assertError(t, err, `stage "templates/t"`)
		})
	}
}

// Null keys reached through an alias or a merge are refused in templates as in stages.
func TestValidateTemplateNullKeysThroughAliases(t *testing.T) {
	const stages = "stages:\n  - {id: a, agents: [auto]}\n"
	for _, doc := range []string{
		"name: f\ntemplates:\n  t: {agents: [auto], <<: {budget: null}}\n" + stages,
		"name: f\nstages:\n  - &s {agents: [auto], id: a}\ntemplates:\n  <<: {t: {agents: [auto], budget: null}}\n",
	} {
		_, err := flow.ParseFile(writeTemp(t, doc))
		assertError(t, err, `stage "templates/t": budget must not be null`)
	}
}

// A template gets the defaults a stage gets, so a stage made from it needs no second pass.
func TestParseTemplateDefaults(t *testing.T) {
	f := parseFlow(t, `
name: f
memory: {path: mem}
templates:
  t: {script: echo, script_before: echo, script_after: echo, script_after_timeout: 1m, reflect: {file: t.md}}
stages:
  - {id: a, agents: [auto]}
  - {id: p, depends_on: [a], stages_from: a/s.json}
`)
	got := f.Templates["t"]
	if got.ScriptTimeout != 5*time.Minute || got.ScriptBeforeTimeout != 5*time.Minute || got.ScriptAfterTimeout != time.Minute {
		t.Errorf("timeouts = %v, %v, %v", got.ScriptTimeout, got.ScriptBeforeTimeout, got.ScriptAfterTimeout)
	}
	if got.Reflect.Mode != flow.ReflectModeRW {
		t.Errorf("reflect mode = %q", got.Reflect.Mode)
	}
}

// parseStderr parses doc and returns what the parser printed to stderr.
func parseStderr(t *testing.T, doc string) string {
	t.Helper()
	path := writeTemp(t, doc)
	return stderrOf(t, func() (*flow.Flow, error) { return flow.ParseFile(path) })
}

// stderrOf returns what parse, which must succeed, printed to stderr.
func stderrOf(t *testing.T, parse func() (*flow.Flow, error)) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	_, parseErr := parse()
	os.Stderr = orig
	w.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	return buf.String()
}

func TestParseFile_WarnsOnTemplatesWithoutInsertionPoint(t *testing.T) {
	unused := "name: f\ntemplates:\n  t: {agents: [auto]}\nstages:\n  - {id: a, agents: [auto]}\n"
	if got := parseStderr(t, unused); !strings.Contains(got, "WARN: "+os.TempDir()) || !strings.Contains(got, "stages_from") {
		t.Errorf("stderr = %q, want a warning that no stage uses the templates", got)
	}
	if got := parseStderr(t, plannedFlow); got != "" {
		t.Errorf("stderr = %q, want nothing for a flow with an insertion point", got)
	}
}

// Bytes already read are parsed like their file, which is not touched: the path only names the flow in warnings.
func TestParse_TakesTheBytesOfAFile(t *testing.T) {
	const unused = "name: f\ntemplates:\n  t: {agents: [auto]}\nstages:\n  - {id: a, agents: [auto]}\n"
	var got *flow.Flow
	stderr := stderrOf(t, func() (f *flow.Flow, err error) {
		got, err = flow.Parse([]byte(unused), "no/such/flow.yaml")
		return got, err
	})
	if want := parseFlow(t, unused); !reflect.DeepEqual(got, want) {
		t.Errorf("flow = %+v, want %+v", got, want)
	}
	if !strings.HasPrefix(stderr, "WARN: no/such/flow.yaml: ") {
		t.Errorf("stderr = %q, want a warning that names the path", stderr)
	}
}

func TestDefinitions(t *testing.T) {
	f := parseFlow(t, `
name: f
templates:
  zeta: {agents: [auto], skills: [glaze], skills_dir: ./lib, hooks: [{id: h, events: all, command: notify, env: {TOKEN: "env:BAKERY_TOKEN"}}]}
  alpha: {agents: [auto], command: oven}
stages:
  - {id: alpha, agents: [auto]}
  - {id: p, depends_on: [alpha], stages_from: alpha/s.json}
`)
	defs := f.Definitions()

	ids := make([]string, len(defs))
	for i, d := range defs {
		ids[i] = d.ID
	}
	// A template may be named as a stage: its id here must stay apart for every map keyed by id.
	if want := []string{"alpha", "p", "templates/alpha", "templates/zeta"}; !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	zeta := defs[3]
	if !slices.Equal(zeta.Skills, []string{"glaze"}) || zeta.SkillsDir != "./lib" || len(zeta.Hooks) != 1 || zeta.Hooks[0].Env["TOKEN"] != "env:BAKERY_TOKEN" {
		t.Errorf("skills and hooks of a template are lost: %+v", zeta)
	}
	if flow.StageIDSafe(defs[2].ID) {
		t.Errorf("template id %q could also be a stage id", defs[2].ID)
	}
	if f.Templates["zeta"].ID != "" || len(f.Stages) != 2 {
		t.Error("Definitions changed the flow")
	}
}

// A flow with templates that is written back to YAML stays a flow: for the schema and for the parser.
func TestTemplatesSurviveMarshal(t *testing.T) {
	want := parseFlow(t, plannedFlow)
	data, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !budgetparity.SchemaAccepts(t, flowSchema, string(data)) {
		t.Errorf("the schema refuses the written flow:\n%s", data)
	}
	if got := parseFlow(t, string(data)); !reflect.DeepEqual(got, want) {
		t.Errorf("read again as %+v, want %+v", got, want)
	}
}

// Without the new fields a flow and its stages serialize as before: runs keep both as JSON.
func TestNewFieldsAreOmittedWhenUnset(t *testing.T) {
	for _, v := range []any{flow.Flow{Name: "f"}, flow.Stage{ID: "a"}} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"Templates", "MaxParallelTotal", "StagesFrom", "MaxStages"} {
			if strings.Contains(string(data), key) {
				t.Errorf("%T: unset %s is written: %s", v, key, data)
			}
		}
	}
}

// A written 0 is told from an absent key: it lifts the limit of the configuration.
func TestFlow_TotalLimit(t *testing.T) {
	const stages = "stages: [{id: a, agents: [auto]}]\n"
	for doc, want := range map[string]struct {
		limit int
		isSet bool
	}{
		"name: f\n":                        {0, false},
		"name: f\nmax_parallel_total: 4\n": {4, true},
		"name: f\nmax_parallel_total: 0\n": {0, true},
		"name: f\ndescription: &none 0\nmax_parallel_total: *none\n": {0, true},
	} {
		limit, isSet := parseFlow(t, doc+stages).TotalLimit()
		if limit != want.limit || isSet != want.isSet {
			t.Errorf("%q: limit = %d, set = %v; want %d, %v", doc, limit, isSet, want.limit, want.isSet)
		}
	}
	built := flow.Flow{MaxParallelTotal: 3} // a flow no file was read for
	if limit, isSet := built.TotalLimit(); limit != 3 || !isSet {
		t.Errorf("limit of a flow built in code = %d, %v; want 3, set", limit, isSet)
	}
}

// The task and the template of a stage made from a template are journaled with the stage; a flow file can write neither.
func TestStage_PlannedFieldsAreJournaledAndNotFlowFields(t *testing.T) {
	stage := flow.Stage{ID: "s", Task: "compare prices", Template: "shop"}
	data, err := json.Marshal(stage)
	if err != nil {
		t.Fatal(err)
	}
	var restored flow.Stage
	if err := json.Unmarshal(data, &restored); err != nil || restored.Task != stage.Task || restored.Template != stage.Template {
		t.Errorf("after a restart task = %q, template = %q, %v; want %q, %q", restored.Task, restored.Template, err, stage.Task, stage.Template)
	}
	stage.Task, stage.Template = "", ""
	if data, err = json.Marshal(stage); err != nil || strings.Contains(string(data), "Task") || strings.Contains(string(data), "Template") {
		t.Errorf("a stage of the flow is journaled as %s, %v; want no Task and no Template", data, err)
	}
	var written flow.Stage
	if err := yaml.Unmarshal([]byte("id: s\ntask: compare prices\ntemplate: shop\n"), &written); err != nil || written.Task != "" || written.Template != "" {
		t.Errorf("a flow file wrote task %q, template %q, %v; want none", written.Task, written.Template, err)
	}
}

func TestStage_RunsNoAgent(t *testing.T) {
	tests := []struct {
		stage flow.Stage
		want  bool
	}{
		{flow.Stage{ID: "point", StagesFrom: "a/plan.json"}, true},
		{flow.Stage{ID: "script", Script: "true"}, true},
		{flow.Stage{ID: "auto", Agents: []flow.AgentType{flow.AgentAuto}}, false},
		{flow.Stage{ID: "plain"}, false},
	}
	for _, tt := range tests {
		if got := tt.stage.RunsNoAgent(); got != tt.want {
			t.Errorf("%s: RunsNoAgent = %v, want %v", tt.stage.ID, got, tt.want)
		}
	}
}
