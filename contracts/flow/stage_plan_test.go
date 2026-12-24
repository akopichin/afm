package flow_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/akopichin/afm/contracts/flow"
)

var bakery = map[string]flow.Stage{"bake": {}, "ice": {}}

func TestCheckStagePlan(t *testing.T) {
	plan, err := flow.CheckStagePlan([]byte(`{
  "version": 1,
  "stages": [
    {"id": "rye", "template": "bake", "name": "Rye", "task": "Dark & <dense>, not �."},
    {"id": "glaze", "template": "ice", "depends_on": ["rye"]}
  ]
}`), bakery, []string{"pick", "cakes"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := flow.StagePlan{Stages: []flow.PlannedStage{
		{ID: "rye", Template: "bake", Name: "Rye", Task: "Dark & <dense>, not �."},
		{ID: "glaze", Template: "ice", DependsOn: []string{"rye"}},
	}}
	if !reflect.DeepEqual(plan, want) {
		t.Errorf("plan = %+v, want %+v", plan, want)
	}
}

func TestCheckStagePlan_Empty(t *testing.T) {
	plan, err := flow.CheckStagePlan([]byte(`{"version": 1, "stages": []}`), nil, nil, 20)
	if err != nil || len(plan.Stages) != 0 {
		t.Errorf("an empty plan adds nothing: plan = %+v, error = %v", plan, err)
	}
}

func TestCheckStagePlan_Errors(t *testing.T) {
	// one is a plan with the given stages.
	one := func(stages string) string { return `{"version": 1, "stages": [` + stages + `]}` }
	const rye = `{"id": "rye", "template": "bake"}`
	cases := []struct {
		name, data string
		errs       []string // every line of the error, in order
	}{
		{"empty file", ``, []string{`line 1: not valid JSON: unexpected end of JSON input`}},
		{"broken JSON", "{\n  \"version\": 1,\n  \"stages\": [}\n", []string{`line 3: not valid JSON: invalid character '}' looking for beginning of value`}},
		{"markdown fence", "```json\n{}\n```", []string{"line 1: not valid JSON: invalid character '`' looking for beginning of value"}},
		{"second document", one("") + ` {}`, []string{`line 1: not valid JSON: invalid character '{' after top-level value`}},
		{"a list", `[]`, []string{`the plan must be an object with version and stages`}},
		{"null", `null`, []string{`the plan must be an object with version and stages`}},
		{"no version, no stages", `{}`, []string{`version must be 1`, `stages must be a list; [] adds nothing`}},
		{"next version", `{"version": 2, "stages": []}`, []string{`version must be 1`}},
		{"version as text", `{"version": "1", "stages": []}`, []string{`version must be 1`}},
		{"null stages", `{"version": 1, "stages": null}`, []string{`stages must be a list; [] adds nothing`}},
		{"stages as an object", `{"version": 1, "stages": {}}`, []string{`stages must be a list; [] adds nothing`}},
		{"unknown keys of the plan", `{"version": 1, "stages": [], "note": 1, "Version": 1}`, []string{`unknown key "Version"; a plan takes version, stages`, `unknown key "note"; a plan takes version, stages`}},
		{"repeated key of the plan", `{"version": 1, "version": 1, "stages": []}`, []string{`key "version" is repeated`}},
		{"stage as text", one(`"rye"`), []string{`stages[0] must be an object`, `stages[0]: id is required`, `stages[0]: template is required`}},
		{"null stage", one(rye + `, null`), []string{`stages[1] must be an object`, `stages[1]: id is required`, `stages[1]: template is required`}},
		{"unknown keys of a stage", one(`{"id": "rye", "template": "bake", "verify": "true", "ID": "x", "command": "rm"}`), []string{
			`stages[0] ("rye"): unknown key "ID"; a stage takes id, template, name, task, depends_on`,
			`stages[0] ("rye"): unknown key "command"; a stage takes id, template, name, task, depends_on`,
			`stages[0] ("rye"): unknown key "verify"; a stage takes id, template, name, task, depends_on`,
		}},
		{"repeated key of a stage", one(`{"id": "a", "id": "rye", "template": "bake"}`), []string{`stages[0] ("rye"): key "id" is repeated`}},
		{"wrong types", one(`{"id": "rye", "template": "bake", "name": 1, "task": null, "depends_on": "x"}`), []string{
			`stages[0] ("rye"): name must be a string`,
			`stages[0] ("rye"): task must be a string`,
			`stages[0] ("rye"): depends_on must be a list of stage ids`,
		}},
		{"wrong dependencies hide nothing", one(`{"id": "rye", "template": "bake", "depends_on": [null, "gone", 7, "rye"]}`), []string{
			`stages[0] ("rye"): depends_on[0] must be a string`,
			`stages[0] ("rye"): depends_on[2] must be a string`,
			`stages[0] ("rye"): depends_on "gone" is not a stage of this plan`,
			`depends_on has a cycle through "rye"`,
		}},
		{"empty dependency next to a stage without id", one(`{"template": "bake", "depends_on": [""]}`), []string{
			`stages[0]: id is required`,
			`stages[0]: depends_on "" is not a stage of this plan`,
		}},
		{"id of a wrong type", one(`{"id": 7, "template": "bake"}`), []string{`stages[0]: id must be a string`, `stages[0]: id is required`}},
		{"no id, no template", one(`{"task": "x"}`), []string{`stages[0]: id is required`, `stages[0]: template is required`}},
		{"unsafe id", one(`{"id": "../rye", "template": "bake"}`), []string{`stages[0] ("../rye"): id must match [A-Za-z0-9._-] (not "." or ".."), at most 100 characters`}},
		{"dot id", one(`{"id": "..", "template": "bake"}`), []string{`stages[0] (".."): id must match`}},
		{"id longer than a directory name", one(`{"id": "` + strings.Repeat("r", 101) + `", "template": "bake"}`), []string{`at most 100 characters`}},
		{"id of the flow", one(`{"id": "Pick", "template": "bake"}`), []string{`stages[0] ("Pick"): id is taken by stage "pick" of the run; letter case does not count`}},
		{"repeated id", one(rye + `, {"id": "RYE", "template": "bake"}`), []string{`stages[1] ("RYE"): id is taken by stages[0] ("rye"); letter case does not count`}},
		{"repeated id hides no cycle", one(`{"id": "rye", "template": "bake", "depends_on": ["rye"]}, ` + rye), []string{
			`stages[1] ("rye"): id is taken by stages[0] ("rye")`,
			`depends_on has a cycle through "rye"`,
		}},
		{"repeated unsafe id", one(`{"id": "a b", "template": "bake"}, {"id": "a b", "template": "bake"}`), []string{
			`stages[0] ("a b"): id must match`,
			`stages[1] ("a b"): id must match`,
			`stages[1] ("a b"): id is taken by stages[0] ("a b")`,
		}},
		{"task in another encoding", "{\"version\": 1,\n\"stages\": [{\"id\": \"rye\", \"template\": \"bake\", \"task\": \"\xff\"}]}", []string{`line 2: not valid UTF-8`}},
		{"another encoding hides nothing", one("{\"id\": \"rye\", \"template\": \"\xff\"}"), []string{`line 1: not valid UTF-8`, `unknown template`}},
		{"another encoding and broken JSON", "{\"note\": \"\xff\",\n}", []string{`line 1: not valid UTF-8`, `line 2: not valid JSON`}},
		{"unknown template", one(`{"id": "rye", "template": "Bake"}`), []string{`stages[0] ("rye"): unknown template "Bake"; the flow has "bake", "ice"`}},
		{"dependency outside the plan", one(`{"id": "rye", "template": "bake", "depends_on": ["pick"]}`), []string{`stages[0] ("rye"): depends_on "pick" is not a stage of this plan`}},
		{"dependency on itself", one(`{"id": "rye", "template": "bake", "depends_on": ["rye"]}`), []string{`depends_on has a cycle through "rye"`}},
		{"two cycles", one(`{"id": "a", "template": "bake", "depends_on": ["b"]}, {"id": "b", "template": "bake", "depends_on": ["a"]},
			{"id": "c", "template": "bake", "depends_on": ["d"]}, {"id": "d", "template": "bake", "depends_on": ["c", "a"]}`), []string{
			`depends_on has a cycle through "a"`,
			`depends_on has a cycle through "c"`,
		}},
		{"over the limit", one(`{"id": "a", "template": "bake"}, {"id": "b", "template": "bake"}, {"id": "c", "template": "bake"}, {"id": "d", "template": "bake"}, {"id": "e", "template": "bake"}`), []string{`the plan has 5 stages, the limit is 4`}},
		// One pass names what the format and the flow each refuse, so the author corrects the file once.
		{"everything at once", `{"version": 3, "extra": 1, "stages": [{"id": "a b", "template": "x", "command": "rm"}, {"id": "rye", "template": "bake", "depends_on": ["gone"], "task": 5}]}`, []string{
			`unknown key "extra"; a plan takes version, stages`,
			`version must be 1`,
			`stages[0] ("a b"): unknown key "command"`,
			`stages[1] ("rye"): task must be a string`,
			`stages[0] ("a b"): id must match`,
			`stages[0] ("a b"): unknown template "x"`,
			`stages[1] ("rye"): depends_on "gone" is not a stage of this plan`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := flow.CheckStagePlan([]byte(tc.data), bakery, []string{"pick", "cakes"}, 4)
			if err == nil {
				t.Fatalf("accepted as %+v", plan)
			}
			lines := strings.Split(err.Error(), "\n")
			if len(lines) != len(tc.errs) {
				t.Fatalf("errors:\n%v\nwant %d lines:\n%s", err, len(tc.errs), strings.Join(tc.errs, "\n"))
			}
			for i, want := range tc.errs {
				if !strings.Contains(lines[i], want) {
					t.Errorf("error %d = %q, want %q", i, lines[i], want)
				}
			}
			if plan.Stages != nil {
				t.Errorf("a refused plan is returned: %+v", plan)
			}
		})
	}
}

func TestCheckStagePlan_SizeLimit(t *testing.T) {
	const doc = `{"version": 1, "stages": []}`
	pad := strings.Repeat(" ", flow.MaxStagePlanBytes-len(doc))
	if _, err := flow.CheckStagePlan([]byte(doc+pad), nil, nil, 20); err != nil {
		t.Errorf("a file of exactly the limit is refused: %v", err)
	}
	_, err := flow.CheckStagePlan([]byte(doc+pad+" "), nil, nil, 20)
	assertError(t, err, "the file is 262145 bytes, the limit is 262144")
}

func TestStagePlanValidate_NoTemplates(t *testing.T) {
	plan := flow.StagePlan{Stages: []flow.PlannedStage{{ID: "rye", Template: "bake"}}}
	assertError(t, plan.Validate(nil, nil, 20), `unknown template "bake"; the flow has no templates`)
}

// Whatever the file holds, reading it never panics, and an accepted plan can be added to a run as it is.
func FuzzCheckStagePlan(f *testing.F) {
	for _, seed := range []string{
		`{"version":1,"stages":[{"id":"a","template":"bake","name":"A","task":"t"},{"id":"b","template":"ice","depends_on":["a"]}]}`,
		`{"version":1,"stages":[]}`,
		`{"version":1,"stages":[{"id":"a","template":"bake","depends_on":["a"]},null,1]}`,
		`{"version":1,"version":1,"stages":[{"id":"a","ID":"b"}]} x`,
		"{\"version\":1,\"stages\":[{\"id\":\"\xff\"}]}",
		`[`, `null`, ``,
	} {
		f.Add([]byte(seed))
	}
	taken := []string{"pick"}
	f.Fuzz(func(t *testing.T, data []byte) {
		plan, err := flow.CheckStagePlan(data, bakery, taken, 3)
		if err != nil {
			return
		}
		if !utf8.Valid(data) {
			t.Fatal("a file that is not UTF-8 accepted: its text was changed")
		}
		if len(plan.Stages) > 3 {
			t.Fatalf("%d stages accepted over the limit", len(plan.Stages))
		}
		seen := slices.Clone(taken)
		for _, s := range plan.Stages {
			if !flow.StageIDSafe(s.ID) || slices.ContainsFunc(seen, func(id string) bool { return strings.EqualFold(id, s.ID) }) {
				t.Fatalf("unsafe or taken id %q accepted", s.ID)
			}
			if _, ok := bakery[s.Template]; !ok {
				t.Fatalf("unknown template %q accepted", s.Template)
			}
			seen = append(seen, s.ID)
		}
		again, err := json.Marshal(map[string]any{"version": 1, "stages": plan.Stages})
		if err != nil {
			t.Fatal(err)
		}
		reread, err := flow.CheckStagePlan(again, bakery, taken, 3)
		if err != nil || !reflect.DeepEqual(reread, plan) {
			t.Fatalf("written again as %s, the plan reads as %+v, error %v; want %+v", again, reread, err, plan)
		}
	})
}
