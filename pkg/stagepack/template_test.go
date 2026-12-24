package stagepack

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

// plannedStages are an author of a stage plan and the insertion point that reads it.
const plannedStages = `stages:
  - id: choose
    agents: [auto]
  - id: chosen
    depends_on: [choose]
    stages_from: choose/stages.json
`

const templateFlow = `name: planned
templates:
  check:
    use: ../packs/review
    with: {reviewer_command: review-opus, max_failures: 2}
  plain: {agents: [auto], prompt: Do it.}
` + plannedStages

func templateNames(f *flow.Flow) []string {
	names := make([]string, 0, len(f.Templates))
	for name := range f.Templates {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// A template takes a pack the way a stage does: parameters, ${pack.dir}, the pinned skill library, the recipes and the
// mounted snapshot. Its record carries the id a template has among the definitions of the flow.
func TestATemplateUsesAPackLikeAStage(t *testing.T) {
	p := newProject(t)
	f, r := p.load(p.flow("planned.yaml", templateFlow))
	check, snap := f.Templates["check"], r.Packs[0].Snapshot.Dir
	if check.Name != "Independent review" || string(check.SkillsDir) != filepath.Join(snap, "skills") || *check.Verify.MaxFailures != 2 ||
		check.Verify.Steps[0].Run != "bash "+snap+"/scripts/gate.sh" || check.Verify.Steps[1].Command != "review-opus" {
		t.Errorf("template = %+v, want the pack's stage on %s", check, snap)
	}
	if f.Templates["plain"].Prompt != "Do it." || len(f.Stages) != 2 {
		t.Errorf("the rest of the flow changed: %+v", f)
	}
	ids := make([]string, 0, len(f.Definitions()))
	for _, d := range f.Definitions() {
		ids = append(ids, d.ID)
	}
	if len(r.Stages) != 1 || !slices.Contains(ids, r.Stages[0].ID) || !reflect.DeepEqual(r.Packs[0].Stages, []string{r.Stages[0].ID}) {
		t.Errorf("records %+v %+v, want one of the definitions %v", r.Stages, r.Packs, ids)
	}
	cfg := MergeConfig(config.Config{}, r)
	if cfg.Docker.Agents["review-opus"].Model != "opus" || len(cfg.Docker.ExtraMounts) != 1 || cfg.Docker.ExtraMounts[0].Path != snap {
		t.Errorf("recipes %+v, mounts %+v: want the pack's", cfg.Docker.Agents, cfg.Docker.ExtraMounts)
	}
}

// The stage that writes the plan chooses a template by its description: a pack that describes only itself still has one.
func TestATemplateIsDescribedByItsPack(t *testing.T) {
	p := newProject(t)
	manifest := func(name, stage string) {
		writeFile(t, filepath.Join(p.root, "packs", name), ManifestFile,
			"schema_version: 2\nkind: stage\nname: "+name+"\nversion: 1.0.0\ndescription: What the pack does\nstage: {agents: [auto]"+stage+"}\n")
	}
	manifest("own", "")
	manifest("staged", ", description: What the stage does")
	f, r := p.load(p.flow("d.yaml", `name: d
templates:
  a: {use: ../packs/own}
  b: {use: ../packs/staged}
  c: {use: ../packs/own, description: What the flow wants}
stages:
  - {id: s, use: ../packs/own}
`))
	for name, want := range map[string]string{"a": "What the pack does", "b": "What the stage does", "c": "What the flow wants"} {
		if got := f.Templates[name].Description; got != want {
			t.Errorf("template %s is described as %q, want %q", name, got, want)
		}
	}
	if got := f.Stages[0].Description; got != "" {
		t.Errorf("a stage got the pack's description %q: its agent would read it as its task", got)
	}
	if got := r.Stages[1]; got.ID != "templates/a" || !slices.Contains(got.FromPack, "description") {
		t.Errorf("record %+v, want the description from the pack", got)
	}
}

// Every error about a template's pack names the template, the pack and its source.
func TestTemplateErrorsNameThePack(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "planner"), "planner", "", "  agents: [planning]\n  plan: plan.md\n")
	const pack = "stage pack review 1.0.0, local "
	for name, c := range map[string]struct {
		template string
		want     []string
	}{
		"missing pack":      {"{use: ../packs/none}", []string{"stage pack local " + filepath.Join(p.root, "packs", "none")}},
		"with without use":  {"{agents: [auto], with: {a: b}}", []string{"with sets the parameters of a stage pack"}},
		"bad source":        {"{use: 42}", []string{"use: must be a path"}},
		"unknown key":       {"{use: ../packs/review, interactiv: true}", []string{"interactiv: unknown key"}},
		"merge key":         {"{<<: {use: ../packs/review}}", []string{"merge key"}},
		"parameter":         {"{use: ../packs/review, with: {nope: 1}}", []string{pack, "with.nope"}},
		"field of the flow": {"{use: ../packs/review, agents: none}", []string{pack, "agents"}},
		"id":                {"{use: ../packs/review, id: x}", []string{"a template cannot set id", pack}},
		"link":              {"{use: ../packs/review, depends_on: [a]}", []string{"a template cannot set depends_on", pack}},
		"field of the pack": {"{use: ../packs/planner}", []string{"a template cannot set plan", "stage pack planner 1.0.0",
			"from the pack: agents, plan"}},
		"no position in the error": {"{use: ../packs/review, verify: []}", []string{"step list must not be empty", pack}},
		"line of the error":        {"{use: ../packs/review, max_parallel: many}", []string{"line ", pack, "afm validate --show-resolved"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := p.loadErr(p.flow("t.yaml", "name: t\ntemplates:\n  x: "+c.template+"\nstages:\n  - {id: a, agents: [auto]}\n"))
			wantErr(t, err, append([]string{`stage "templates/x"`}, c.want...)...)
		})
	}

	writeStagePack(t, filepath.Join(p.root, "packs", "ask"), "ask", "  topic: {}\n", "  script: echo ${params.topic}\n")
	err := p.loadErr(p.flow("p.yaml", "name: p\ntemplates:\n  x: {use: ../packs/ask}\nstages:\n  - {id: a, agents: [auto]}\n"))
	wantErr(t, err, "with.topic is required")
	if strings.Contains(err.Error(), "the template comes from") {
		t.Errorf("error %q sends the author of a declared template to a library", err)
	}

	err = p.loadErr(p.flow("m.yaml", "name: m\nbase: &base\n  templates:\n    x: {use: ../packs/review}\n<<: *base\nstages:\n  - {id: a, agents: [auto]}\n"))
	wantErr(t, err, "templates", "directly")
}

// An error of the flow's own stage or template is not blamed on the pack of a template that would fail the same way.
func TestTemplatePacksAreNotBlamedForTheFlowsOwnErrors(t *testing.T) {
	p := newProject(t)
	for name, c := range map[string]struct{ flow, want string }{
		"stage without an id":          {"templates:\n  x: {use: ../packs/review}\nstages:\n  - {agents: [auto]}\n", "id must match"},
		"template before a pack stage": {"templates:\n  x: {agents: [auto], verify: []}\nstages:\n  - {id: a, use: ../packs/review, verify: []}\n", "step list must not be empty"},
	} {
		t.Run(name, func(t *testing.T) {
			err := p.loadErr(p.flow("own.yaml", "name: own\n"+c.flow))
			wantErr(t, err, c.want)
			if strings.Contains(err.Error(), "stage pack") {
				t.Errorf("the flow's own error is blamed on a pack: %v", err)
			}
		})
	}
}

// A stage and a template on two versions of one pack would share its command names: refused like two such stages.
func TestATemplateAndAStageShareOneVersionOfAPack(t *testing.T) {
	p := newProject(t)
	writeReviewPack(t, filepath.Join(p.root, "vendor", "review"), "1.1.0")
	err := p.loadErr(p.flow("two.yaml", "name: two\ntemplates:\n  other: {use: ../vendor/review}\nstages:\n  - {id: first, use: ../packs/review}\n"))
	wantErr(t, err, `stage "templates/other": use: stage pack review is used in two versions`, `stage "first" has 1.0.0`)
}

// A reader that cannot expand packs refuses them in templates too.
func TestParseWithoutPacksRefusesPacksOfTemplates(t *testing.T) {
	p := newProject(t)
	_, err := ParseWithoutPacks(p.flow("planned.yaml", templateFlow))
	wantErr(t, err, `stage "templates/check"`, "stage pack")
	_, err = ParseWithoutPacks(p.flow("library.yaml", "name: l\ntemplates_from:\n  - use: ../packs\n"+plannedStages))
	wantErr(t, err, "templates_from", "stage pack")
	if _, err := ParseWithoutPacks(p.flow("empty.yaml", "name: l\ntemplates_from: []\n"+plannedStages)); err != nil {
		t.Errorf("a flow that takes nothing from packs: %v", err)
	}
}

// A continued run keeps its pack templates: neither the pack's folder nor the flow changes what is still to be added.
func TestContinueTakesThePackTemplatesFromTheRecord(t *testing.T) {
	p := newProject(t)
	path := p.flow("planned.yaml", templateFlow)
	runDir, start := p.startRun(path)
	want := mustParse(t, start).Templates["check"]
	writeReviewV2(t, filepath.Join(p.root, "packs", "review"))
	writeReviewPack(t, filepath.Join(p.root, "packs", "later"), "1.0.0")

	for name, c := range map[string]struct {
		flow    string
		changes map[string]string
	}{
		"pack edited": {templateFlow, map[string]string{"templates/check": "now has other content"}},
		"template edited": {strings.Replace(templateFlow, "max_failures: 2}", "max_failures: 9}\n    budget: {tokens: 5}", 1),
			map[string]string{"templates/check": "its use in the flow file changed"}},
		// The run keeps the budget it recorded for a template, so an edited one is a change that does not apply.
		"template budget edited": {strings.Replace(templateFlow, "max_failures: 2}", "max_failures: 2}\n    budget: {tokens: 5}", 1),
			map[string]string{"templates/check": "its use in the flow file changed"}},
		"template removed": {"name: planned\ntemplates:\n  plain: {agents: [auto], prompt: Do it.}\n" + plannedStages,
			map[string]string{"templates/check": "no longer comes from a stage pack"}},
		"all templates removed": {"name: planned\n" + plannedStages, map[string]string{"templates/check": "no longer comes from a stage pack"}},
		"template without its pack": {"name: planned\ntemplates:\n  check: {agents: [auto], prompt: Mine.}\n" + plannedStages,
			map[string]string{"templates/check": "no longer comes from a stage pack"}},
		"template added on a new pack": {strings.Replace(templateFlow, "  plain:", "  later: {use: ../packs/later}\n  plain:", 1),
			map[string]string{"templates/check": "now has other content", "templates/later": "not part of this run"}},
	} {
		t.Run(name, func(t *testing.T) {
			p.flow("planned.yaml", c.flow)
			f, r, err := p.continueRun(path, runDir)
			if err != nil {
				t.Fatalf("continue: %v", err)
			}
			if got := f.Templates["check"]; !reflect.DeepEqual(got, want) {
				t.Errorf("template = %+v, want the recorded %+v", got, want)
			}
			if _, ok := f.Templates["plain"]; ok != strings.Contains(c.flow, "plain:") {
				t.Errorf("templates %v, want the plain one as the flow has it", templateNames(f))
			}
			if _, ok := f.Templates["later"]; ok {
				t.Error("a template the run did not start with got into it")
			}
			wantChanges(t, p.changes(r), c.changes)
		})
	}
}

// A continued run whose recorded pack stage left the flow does not take a new pack template either.
func TestContinueWithoutAnyRecordedUseLeavesOutANewPackTemplate(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	runDir, _ := p.startRun(path)
	writeReviewPack(t, filepath.Join(p.root, "packs", "later"), "1.0.0")
	p.flow("alpha.yaml", "name: alpha\ntemplates:\n  later: {use: ../packs/later}\n"+plannedStages)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	if len(f.Templates) != 0 || len(f.Stages) != 2 {
		t.Errorf("flow = %+v, want its stages without the new template", f)
	}
	changes := p.changes(r)
	wantChanges(t, changes, map[string]string{"review": "no longer in the flow file", "templates/later": "not part of this run"})
	handed, err := HandOver(r, changes)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustParse(t, taken); !reflect.DeepEqual(got, f) {
		t.Errorf("the container parsed %+v, want the host's %+v", got, f)
	}
}

// A template keeps its record whatever id the flow writes into it, also that of a pack stage it no longer has.
func TestContinueDoesNotTakeATemplateForAStage(t *testing.T) {
	p := newProject(t)
	const template = "templates:\n  check: {use: ../packs/review, with: {max_failures: 7}%s}\n"
	path := p.flow("both.yaml", "name: both\n"+fmt.Sprintf(template, "")+plannedStages+"  - {id: review, use: ../packs/review}\n")
	runDir, _ := p.startRun(path)
	p.flow("both.yaml", "name: both\n"+fmt.Sprintf(template, ", id: review")+plannedStages)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	if got := f.Templates["check"].Verify.MaxFailures; got == nil || *got != 7 {
		t.Errorf("max_failures = %v, want the template's 7", got)
	}
	wantChanges(t, p.changes(r), map[string]string{"review": "no longer in the flow file"})
}

// A flow that cannot be parsed is refused as the user wrote it, not as a continued run would rewrite it.
func TestContinueOnAFlowThatDoesNotParse(t *testing.T) {
	p := newProject(t)
	path := p.flow("planned.yaml", templateFlow)
	runDir, _ := p.startRun(path)
	broken := "name: planned\ntemplates:\n  plain: {agents: [auto]}\nstages: being edited\n"
	_, r, err := p.continueRun(p.flow("planned.yaml", broken), runDir)
	if err == nil || string(r.Bytes()) != broken {
		t.Errorf("continued on %q: %v", r.Bytes(), err)
	}
}

// A flow file emptied after the start reads like any flow without stages.
func TestContinueOnAnEmptyFlowFile(t *testing.T) {
	p := newProject(t)
	path := p.flow("planned.yaml", templateFlow)
	runDir, _ := p.startRun(path)
	if _, _, err := p.continueRun(p.flow("planned.yaml", ""), runDir); err != nil {
		t.Error(err)
	}
}

func mustParse(t *testing.T, r Resolved) *flow.Flow {
	t.Helper()
	f, err := Parse(r)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The container of a Docker run takes the host's templates, the pack folder gone.
func TestAHandedOverFlowKeepsItsTemplates(t *testing.T) {
	p := newProject(t)
	path := p.flow("planned.yaml", templateFlow)
	hostFlow, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(p.root, "packs")); err != nil {
		t.Fatal(err)
	}
	r, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustParse(t, r); !reflect.DeepEqual(got, hostFlow) {
		t.Errorf("the container parsed %+v, want the host's %+v", got, hostFlow)
	}
}

// A run started without stage packs has fixed its templates as well: whatever packs its flow takes templates from now,
// it goes on without them and says so. A stage that uses a pack is still expanded as in a new run.
func TestContinueOfARunWithoutPacksTakesNoPackTemplate(t *testing.T) {
	const plain = "  plain: {agents: [auto], prompt: Do it.}\n"
	const templates = "templates:\n" + plain
	for name, c := range map[string]struct {
		flow    string
		changes map[string]string
		// stages and packs are how many the continued flow has.
		stages, packs int
	}{
		"library out of reach": {flow: templates + "templates_from: [{use: ../nowhere}]\n" + plannedStages, stages: 2, changes: map[string]string{"": "nowhere"}},
		"library":              {flow: templates + "templates_from: [{use: ../packs}]\n" + plannedStages, stages: 2, changes: map[string]string{"templates/review": "not part of this run"}},
		"merged library":       {flow: "base: &base\n  templates_from: [{use: ../packs}]\n<<: *base\n" + templates + plannedStages, stages: 2, changes: map[string]string{"": "directly"}},
		"declared template":    {flow: templates + "  check: {use: ../packs/none}\n" + plannedStages, stages: 2, changes: map[string]string{"templates/check": "not part of this run"}},
		"merged templates": {flow: "base: &base\n  templates:\n    check: {use: ../packs/review}\n  " + plain + "<<: *base\n" + plannedStages,
			stages: 2, changes: map[string]string{"": "directly"}},
		"merged template": {flow: "base: &base\n  check: {use: ../packs/review}\n" + templates + "  <<: *base\n" + plannedStages,
			stages: 2, changes: map[string]string{"": "directly"}},
		"anchor in the template": {flow: templates + "  check: {use: ../packs/review, prompt: &task Choose.}\nstages:\n" +
			"  - {id: choose, agents: [auto], prompt: *task}\n  - {id: chosen, depends_on: [choose], stages_from: choose/stages.json}\n",
			stages: 2, changes: map[string]string{"templates/check": "not part of this run"}},
		"stage with a pack too": {flow: templates + "templates_from: [{use: ../nowhere}]\n" + plannedStages + "  - {id: extra, use: ../packs/review}\n",
			changes: map[string]string{"": "nowhere"}, stages: 3, packs: 1},
		"no stages left": {flow: templates + "templates_from: [{use: ../nowhere}]\nstages: []\n", changes: map[string]string{"": "nowhere"}},
		"no stages key":  {flow: templates + "templates_from: [{use: ../nowhere}]\n", changes: map[string]string{"": "nowhere"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProject(t)
			path := p.flow("planned.yaml", "name: planned\n"+c.flow)
			runDir := t.TempDir()
			f, r, err := p.continueRun(path, runDir)
			if err != nil {
				t.Fatalf("continue: %v", err)
			}
			if got := templateNames(f); !slices.Equal(got, []string{"plain"}) || f.Templates["plain"].Prompt != "Do it." {
				t.Errorf("templates %v, want the plain one", got)
			}
			if len(f.Stages) != c.stages || len(r.Packs) != c.packs {
				t.Errorf("stages %+v on packs %+v", f.Stages, r.Packs)
			}
			if !r.HasPacks() {
				t.Error("the flow counts as one afm parses as written, want the libraries it leaves out known")
			}
			changes := p.changes(r)
			wantChanges(t, changes, c.changes)

			handed, err := HandOver(r, changes)
			if err != nil {
				t.Fatal(err)
			}
			taken, err := resolveInContainer(path, handed)
			if err != nil {
				t.Fatal(err)
			}
			if got := mustParse(t, taken); !reflect.DeepEqual(got, f) || !reflect.DeepEqual(p.changes(taken), changes) {
				t.Errorf("the container has %+v and changes %+v, want the host's %+v and %+v", got, p.changes(taken), f, changes)
			}
			if err := Record(runDir, taken, changes); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(runDir, ProvenanceFile)); (err == nil) != (c.packs > 0) {
				t.Errorf("record of the stage packs: %v, want one only for a run that has some", err)
			}
			if feed, err := os.ReadFile(filepath.Join(runDir, "notices.jsonl")); err != nil || strings.Count(string(feed), "\n") != len(changes) {
				t.Errorf("feed %q, %v; want %d notices", feed, err, len(changes))
			}
		})
	}
}

// The start asks for a run without a record, by the stages of the flow, only when the flow takes templates from packs:
// any other flow needs none.
func TestOnlyPackTemplatesNeedARunWithoutARecord(t *testing.T) {
	p := newProject(t)
	planned := []string{"choose", "chosen"}
	for name, c := range map[string]struct {
		flow string
		want []string
	}{
		"library":           {"templates_from: [{use: ../packs}]\n" + plannedStages, planned},
		"template":          {"templates: {check: {use: ../packs/review}}\n" + plannedStages, planned},
		"merged stages":     {"x-first: &first choose\ncommon: &c\n  stages: [{id: *first, agents: [auto]}, {id: chosen, depends_on: [choose], stages_from: choose/stages.json}]\n<<: *c\ntemplates_from: [{use: ../packs}]\n", planned},
		"no stages left":    {"templates_from: [{use: ../packs}]\nstages: []\n", []string{}},
		"empty library":     {"templates_from: []\n" + plannedStages, nil},
		"plain templates":   {"templates: {plain: {agents: [auto]}}\n" + plannedStages, nil},
		"stage with a pack": {"stages:\n  - {id: review, use: ../packs/review}\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			var asked [][]string
			_, err := Resolve(t.Context(), p.flow("f.yaml", "name: f\n"+c.flow), Options{CacheRoot: p.cache, Continue: func(_ string, stageIDs []string) string {
				asked = append(asked, stageIDs)
				return ""
			}})
			if err != nil || !reflect.DeepEqual(asked, [][]string{c.want}) {
				t.Errorf("asked %v, %v; want %v once", asked, err, c.want)
			}
		})
	}
}

// The recorded templates of a run stay when the flow now brings its templates in through a merge key.
func TestContinueKeepsTemplatesOfAFlowThatMergesThemNow(t *testing.T) {
	p := newProject(t)
	path := p.flow("planned.yaml", templateFlow)
	runDir, start := p.startRun(path)
	want := mustParse(t, start)
	p.flow("planned.yaml", "name: planned\nbase: &base\n"+strings.TrimPrefix(strings.ReplaceAll(strings.TrimSuffix(templateFlow, plannedStages), "\n", "\n  "), "name: planned\n")+
		"\n<<: *base\n"+plannedStages)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("flow %+v, want %+v", f, want)
	}
	wantChanges(t, p.changes(r), map[string]string{"": "directly"})
}
