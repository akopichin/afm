package stagepack

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

const reviewManifest = `schema_version: 2
kind: stage
name: review
version: %s
agents: agents.yaml
resources: [scripts, skills]
params:
  reviewer_command: {default: review-astra}
  max_failures: {type: int, default: 3}
stage:
  name: Independent review
  agents: [auto]
  skills_dir: skills
  prompt: Follow ${pack.dir}/skills/review/SKILL.md; keep $${params.literal} and ${HOME} as text.
  verify:
    steps:
      - name: gate
        run: bash ${pack.dir}/scripts/gate.sh
      - name: review
        command: ${params.reviewer_command}
        prompt: Review the diff of this stage.
    max_failures: ${params.max_failures}
`

const reviewAgents = `docker:
  agents:
    review-astra:
      type: codex
      model: gpt-6.2-astra
    review-opus:
      type: codex
      model: opus
`

// writeReviewPack lays out the review pack at dir.
func writeReviewPack(t *testing.T, dir, version string) {
	t.Helper()
	writeFile(t, dir, ManifestFile, fmt.Sprintf(reviewManifest, version))
	writeFile(t, dir, "agents.yaml", reviewAgents)
	writeFile(t, dir, "scripts/gate.sh", "#!/bin/sh\nexit 0\n")
	writeFile(t, dir, "skills/review/SKILL.md", "# review\n")
}

// writeStagePack lays out a pack without agents whose stage.yaml carries the given params and stage blocks.
func writeStagePack(t *testing.T, dir, name, params, stage string) {
	t.Helper()
	manifest := "schema_version: 2\nkind: stage\nname: " + name + "\nversion: 1.0.0\nresources: [scripts]\n"
	if params != "" {
		manifest += "params:\n" + params
	}
	writeFile(t, dir, ManifestFile, manifest+"stage:\n"+stage)
	writeFile(t, dir, "scripts/gate.sh", "#!/bin/sh\nexit 0\n")
}

// project is a flows directory with the review pack next to it, and a cache for the snapshots.
type project struct {
	t     *testing.T
	root  string
	cache string
}

func newProject(t *testing.T) project {
	t.Helper()
	useTestTempDir(t)
	p := project{t: t, root: t.TempDir(), cache: newCache(t)}
	writeReviewPack(t, filepath.Join(p.root, "packs", "review"), "1.0.0")
	return p
}

func (p project) flow(name, content string) string {
	p.t.Helper()
	writeFile(p.t, p.root, "flows/"+name, content)
	return filepath.Join(p.root, "flows", name)
}

func (p project) resolve(path string) (Resolved, error) {
	return Resolve(context.Background(), path, Options{CacheRoot: p.cache})
}

// load resolves and parses the flow file and fails the test on any error.
func (p project) load(path string) (*flow.Flow, Resolved) {
	p.t.Helper()
	r, err := p.resolve(path)
	if err != nil {
		p.t.Fatalf("resolve %s: %v", path, err)
	}
	f, err := Parse(r)
	if err != nil {
		p.t.Fatalf("parse %s: %v", path, err)
	}
	return f, r
}

// loadErr resolves and parses the flow file and returns the first error.
func (p project) loadErr(path string) error {
	p.t.Helper()
	r, err := p.resolve(path)
	if err != nil {
		return err
	}
	if _, err := Parse(r); err != nil {
		return err
	}
	p.t.Fatalf("%s loaded without an error", path)
	return nil
}

func stageByID(t *testing.T, f *flow.Flow, id string) flow.Stage {
	t.Helper()
	for _, s := range f.Stages {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("flow %s has no stage %s", f.Name, id)
	return flow.Stage{}
}

func wantErr(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one containing %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err, part)
		}
	}
}

const alphaFlow = `name: alpha
stages:
  - id: implement
    name: Implement
    agents: [auto]
  - use: ../packs/review
    id: review
    depends_on: [implement]
    with:
      reviewer_command: review-opus
      max_failures: 2
`

const betaFlow = `name: beta
stages:
  - id: build
    name: Build
    script: make
  - use: ../packs/review
    id: check
    depends_on: [build]
`

// One pack serves two flows with other predecessors and other parameters; values keep their types, ${pack.dir}
// becomes the snapshot and skills_dir is pinned to it.
func TestResolveOnePackInTwoFlowsWithDifferentParams(t *testing.T) {
	p := newProject(t)
	alpha, ra := p.load(p.flow("alpha.yaml", alphaFlow))
	beta, rb := p.load(p.flow("beta.yaml", betaFlow))

	if len(ra.Packs) != 1 || len(rb.Packs) != 1 || ra.Packs[0].Snapshot != rb.Packs[0].Snapshot {
		t.Fatalf("packs %+v and %+v: one content, one snapshot", ra.Packs, rb.Packs)
	}
	snap := ra.Packs[0].Snapshot.Dir
	review := stageByID(t, alpha, "review")
	check := stageByID(t, beta, "check")
	for _, c := range []struct {
		stage       flow.Stage
		dep, review string
		failures    int
	}{{review, "implement", "review-opus", 2}, {check, "build", "review-astra", 3}} {
		s := c.stage
		if s.Name != "Independent review" || !s.IsAuto() || !reflect.DeepEqual(s.DependsOn, []string{c.dep}) {
			t.Errorf("stage %s: name %q agents %v depends_on %v", s.ID, s.Name, s.Agents, s.DependsOn)
		}
		if got := string(s.SkillsDir); got != filepath.Join(snap, "skills") {
			t.Errorf("stage %s skills_dir = %q, want the snapshot's", s.ID, got)
		}
		if len(s.Verify.Steps) != 2 || s.Verify.Steps[0].Run != "bash "+snap+"/scripts/gate.sh" || s.Verify.Steps[1].Command != c.review {
			t.Errorf("stage %s verify steps = %+v", s.ID, s.Verify.Steps)
		}
		if s.Verify.MaxFailures == nil || *s.Verify.MaxFailures != c.failures {
			t.Errorf("stage %s max_failures = %v, want %d", s.ID, s.Verify.MaxFailures, c.failures)
		}
		want := "Follow " + snap + "/skills/review/SKILL.md; keep ${params.literal} and ${HOME} as text."
		if s.Prompt != want {
			t.Errorf("stage %s prompt = %q, want %q", s.ID, s.Prompt, want)
		}
	}

	rec := ra.Packs[0]
	if rec.Name != "review" || rec.Version != "1.0.0" || rec.Source.Location != filepath.Join(p.root, "packs", "review") ||
		!reflect.DeepEqual(rec.Stages, []string{"review"}) {
		t.Errorf("provenance %+v", rec)
	}
	st := ra.Stages[0]
	wantParams := []ParamValue{{Name: "max_failures", Value: "2"}, {Name: "reviewer_command", Value: "review-opus"}}
	if st.ID != "review" || !reflect.DeepEqual(st.Params, wantParams) ||
		!reflect.DeepEqual(st.FromFlow, []string{"id", "depends_on"}) ||
		!reflect.DeepEqual(st.FromPack, []string{"name", "agents", "skills_dir", "prompt", "verify"}) {
		t.Errorf("stage record %+v", st)
	}
	if got := rb.Stages[0].Params; !got[0].Default || !got[1].Default {
		t.Errorf("beta takes the defaults, record %+v", got)
	}
}

// A partial pack leaves the stage type to the flow; a field next to use replaces the pack's field as a whole.
func TestResolvePartialPackIsCompletedByTheFlow(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "docs"), "docs", "", `  name: Docs
  prompt: Write the docs.
  artifacts:
    - {name: notes, path: notes.md}
`)
	f, r := p.load(p.flow("docs.yaml", `name: docs
stages:
  - use: ../packs/docs
    id: docs
    agents: [auto]
    interactive: true
    artifacts:
      - {name: guide, path: guide.md}
`))
	s := stageByID(t, f, "docs")
	if !s.IsAuto() || !s.Interactive || s.Name != "Docs" || s.Prompt != "Write the docs." {
		t.Errorf("stage %+v", s)
	}
	if len(s.Artifacts) != 1 || s.Artifacts[0].Name != "guide" {
		t.Errorf("artifacts %+v: the flow's list replaces the pack's", s.Artifacts)
	}
	if got := r.Stages[0]; !reflect.DeepEqual(got.FromPack, []string{"name", "prompt"}) ||
		!reflect.DeepEqual(got.FromFlow, []string{"id", "agents", "interactive", "artifacts"}) {
		t.Errorf("stage record %+v", got)
	}
}

// The final stage is validated by the flow parser, and its error names the pack and where each field came from.
func TestResolveAttributesAnInvalidStageToItsPack(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "docs"), "docs", "", "  name: Docs\n  prompt: Write the docs.\n")
	err := p.loadErr(p.flow("docs.yaml", "name: docs\nstages:\n  - use: ../packs/docs\n    id: docs\n    max_parallel: 2\n"))
	wantErr(t, err, `stage "docs": must have planning agent`, "stage pack docs 1.0.0",
		"local "+filepath.Join(p.root, "packs", "docs"), "sha256:", "from the pack: name, prompt", "from the flow: id, max_parallel")
}

// A type error in a field the flow overrides points at a line of the expanded flow; the stage that holds the line
// is named.
func TestResolveAttributesALineOfTheExpandedFlow(t *testing.T) {
	p := newProject(t)
	err := p.loadErr(p.flow("alpha.yaml", alphaFlow+"    max_parallel: many\n"))
	wantErr(t, err, "line ", `stage "review" comes from stage pack review 1.0.0`, "from the flow: id, depends_on, max_parallel",
		"afm validate --show-resolved")
}

func TestResolveStageTypeIsTheFirstToBeSet(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "gate"), "gate", "", "  name: Gate\n  script: bash ${pack.dir}/scripts/gate.sh\n")
	err := p.loadErr(p.flow("a.yaml", "name: a\nstages:\n  - use: ../packs/gate\n    id: gate\n    agents: [auto]\n"))
	wantErr(t, err, `stage "gate"`, "script", "agents")

	err = p.loadErr(p.flow("b.yaml", "name: b\nstages:\n  - use: ../packs/review\n    id: review\n    script: make\n"))
	wantErr(t, err, `stage "review"`, "agents", "script")

	// The flow may still replace the field that gives the type with one of the same kind.
	f, _ := p.load(p.flow("c.yaml", "name: c\nstages:\n  - use: ../packs/gate\n    id: gate\n    script: make gate\n"))
	if s := stageByID(t, f, "gate"); s.Script != "make gate" {
		t.Errorf("script = %q", s.Script)
	}
}

func TestResolveRejectsWrongParameters(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "focus"), "focus", "  focus: {}\n  steps: {type: list, default: [a]}\n",
		"  name: Focus\n  agents: [auto]\n  prompt: Look at ${params.focus}.\n")
	use := func(with string) error {
		return p.loadErr(p.flow("f.yaml", "name: f\nstages:\n  - use: ../packs/focus\n    id: focus\n"+with))
	}
	wantErr(t, use(""), `stage "focus"`, "with.focus is required")
	wantErr(t, use("    with: {focus: x, nope: 1}\n"), "with.nope", "no parameter", "focus, steps")
	wantErr(t, use("    with: {focus: 3}\n"), "with.focus", "want string, got int")
	wantErr(t, use("    with: {focus: x, steps: a}\n"), "with.steps", "want list, got string")
	wantErr(t, use("    with: [focus]\n"), "with: must be a mapping")
	wantErr(t, use("    with: {focus: x, focus: y}\n"), "with.focus: duplicate")
}

// The stage id is the flow's and need not be the pack's name, so an error found in a loaded pack names the pack.
func TestResolveErrorsOfALoadedPackNameThePack(t *testing.T) {
	p := newProject(t)
	packDir := filepath.Join(p.root, "packs", "focus")
	writeStagePack(t, packDir, "focus", "  focus: {}\n", "  name: Focus\n  agents: [auto]\n  prompt: Look at ${params.focus}.\n")
	writeStagePack(t, filepath.Join(p.root, "packs", "sk"), "sk", "", "  name: S\n  agents: [auto]\n  skills_dir: "+t.TempDir()+"\n")
	use := func(pack, rest string) error {
		return p.loadErr(p.flow("f.yaml", "name: f\nstages:\n  - use: ../packs/"+pack+"\n    id: check\n"+rest))
	}
	pack := "stage pack focus 1.0.0, local " + packDir + ", sha256:"
	for name, c := range map[string]struct {
		pack, rest string
		want       []string
	}{
		"unknown parameter":   {"focus", "    with: {focus: x, nope: 1}\n", []string{pack, "with.nope", "no parameter"}},
		"wrong type":          {"focus", "    with: {focus: 3}\n", []string{pack, "with.focus", "want string, got int"}},
		"missing parameter":   {"focus", "", []string{pack, "with.focus is required"}},
		"unknown placeholder": {"focus", "    with: {focus: x}\n    description: ${params.nope}\n", []string{pack, "description", "${params.nope}"}},
		"stage type":          {"focus", "    with: {focus: x}\n    script: make\n", []string{pack, "agent stage", "script"}},
		"skills_dir outside":  {"sk", "", []string{"stage pack sk 1.0.0, local ", "stage.skills_dir", "outside the pack"}},
	} {
		t.Run(name, func(t *testing.T) {
			wantErr(t, use(c.pack, c.rest), append([]string{`stage "check"`}, c.want...)...)
		})
	}
}

// A manifest that fails its own checks is named by the pack name it declares, not only by its folder.
func TestResolveInvalidManifestNamesThePack(t *testing.T) {
	p := newProject(t)
	dir := filepath.Join(p.root, "packs", "outres")
	writeFile(t, dir, ManifestFile, "schema_version: 2\nkind: stage\nname: gatekeeper\nversion: 1.0.0\nresources: [../shared]\nstage: {agents: [auto]}\n")
	err := p.loadErr(p.flow("r.yaml", "name: r\nstages:\n  - use: ../packs/outres\n    id: check\n"))
	wantErr(t, err, `stage "check"`, "local "+dir, "stage pack manifest stage.yaml of pack gatekeeper", `resources[0] "../shared" leaves the package root`)
}

func TestResolveRejectsUnknownPlaceholders(t *testing.T) {
	p := newProject(t)
	for name, prompt := range map[string]string{
		"param":  "Use ${params.nope}.",
		"pack":   "Use ${pack.root}.",
		"inlist": "Use ${params.steps} here.",
	} {
		t.Run(name, func(t *testing.T) {
			writeStagePack(t, filepath.Join(p.root, "packs", name), name, "  steps: {type: list, default: [a]}\n",
				"  name: X\n  agents: [auto]\n  prompt: "+prompt+"\n")
			err := p.loadErr(p.flow(name+".yaml", "name: x\nstages:\n  - use: ../packs/"+name+"\n    id: x\n"))
			wantErr(t, err, `stage "x"`, "stage.prompt")
		})
	}
}

// A list parameter is a whole value: it becomes the list itself, items of any shape included.
func TestResolveListParameterIsAWholeValue(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "out"), "out", "  outputs: {type: list, default: [{name: report, path: report.md}]}\n",
		"  name: Out\n  agents: [auto]\n  artifacts: ${params.outputs}\n")
	f, _ := p.load(p.flow("o.yaml", `name: o
stages:
  - use: ../packs/out
    id: one
  - use: ../packs/out
    id: two
    with:
      outputs:
        - {name: a, path: a.md}
        - {name: b, path: b.md}
`))
	if got := stageByID(t, f, "one").Artifacts; len(got) != 1 || got[0].Path != "report.md" {
		t.Errorf("default list artifacts = %+v", got)
	}
	if got := stageByID(t, f, "two").Artifacts; len(got) != 2 || got[1].Name != "b" {
		t.Errorf("flow list artifacts = %+v", got)
	}
}

// A field next to use is written for this pack, so ${pack.dir} and parameters work in it too.
func TestResolveSubstitutesInTheFlowsOverrides(t *testing.T) {
	p := newProject(t)
	f, r := p.load(p.flow("o.yaml", `name: o
stages:
  - use: ../packs/review
    id: review
    verify: sh ${pack.dir}/scripts/gate.sh --as ${params.reviewer_command}
`))
	snap := r.Packs[0].Snapshot.Dir
	if got := stageByID(t, f, "review").Verify.Steps; len(got) != 1 || got[0].Run != "sh "+snap+"/scripts/gate.sh --as review-astra" {
		t.Errorf("verify = %+v", got)
	}
}

func TestResolveOneVersionOfAPackPerFlow(t *testing.T) {
	p := newProject(t)
	writeReviewPack(t, filepath.Join(p.root, "vendor", "review"), "1.1.0")
	err := p.loadErr(p.flow("two.yaml", `name: two
stages:
  - use: ../packs/review
    id: first
  - use: ../vendor/review
    id: second
`))
	// Each stage's source tells the two use apart, also when both packs carry the same version.
	wantErr(t, err, `stage "second": use: stage pack review is used in two versions`,
		`stage "first" has 1.0.0, local `+filepath.Join(p.root, "packs", "review"),
		`stage "second" has 1.1.0, local `+filepath.Join(p.root, "vendor", "review"))
}

func TestResolveUseSiteRules(t *testing.T) {
	p := newProject(t)
	for name, c := range map[string]struct{ stage, want string }{
		"with without use": {"  - id: x\n    name: X\n    agents: [auto]\n    with: {a: 1}\n", `stage "x": with sets the parameters of a stage pack`},
		"no id":            {"  - use: ../packs/review\n", "stages[0]: id is required"},
		"unknown key":      {"  - use: ../packs/review\n    id: x\n    interactiv: true\n", "interactiv: unknown key"},
		"duplicate key":    {"  - use: ../packs/review\n    id: x\n    name: a\n    name: b\n", `mapping key "name" already defined`},
		"missing pack":     {"  - use: ../packs/none\n    id: x\n", `stage "x": stage pack local ` + filepath.Join(p.root, "packs", "none")},
		"bad source":       {"  - use: 42\n    id: x\n", `stage "x": use: must be a path`},
	} {
		t.Run(name, func(t *testing.T) {
			wantErr(t, p.loadErr(p.flow("u.yaml", "name: u\nstages:\n"+c.stage)), c.want)
		})
	}
}

func TestResolveRefusesMergeKeysAroundPackStages(t *testing.T) {
	p := newProject(t)
	err := p.loadErr(p.flow("m.yaml", `name: m
templates:
  review: &review {use: ../packs/review}
stages:
  - <<: *review
    id: review
`))
	wantErr(t, err, `stage "review"`, "merge key")

	err = p.loadErr(p.flow("n.yaml", `name: n
base: &base
  stages:
    - use: ../packs/review
      id: review
<<: *base
`))
	wantErr(t, err, "stages", "directly")
}

// An anchor inside a field a pack replaces cannot be referenced elsewhere: the expanded flow would not parse.
func TestResolveAnchorsAndAliases(t *testing.T) {
	p := newProject(t)
	f, _ := p.load(p.flow("a.yaml", `name: a
stages:
  - use: ../packs/review
    id: one
    with: &params {max_failures: 5}
    depends_on: &deps []
  - use: ../packs/review
    id: two
    with: *params
    depends_on: *deps
`))
	if s := stageByID(t, f, "two"); *s.Verify.MaxFailures != 5 {
		t.Errorf("aliased with: max_failures = %d", *s.Verify.MaxFailures)
	}
	err := p.loadErr(p.flow("b.yaml", `name: b
stages:
  - use: ../packs/review
    id: one
    with: {reviewer_command: &who review-opus}
  - id: two
    name: Two
    agents: [auto]
    command: *who
`))
	wantErr(t, err, "*who")
}

// A flow without packs is parsed exactly as before: the same flow, the same error, nothing written.
func TestResolvePlainFlowIsUntouched(t *testing.T) {
	p := newProject(t)
	plain := p.flow("plain.yaml", "name: plain\nstages:\n  - id: a\n    name: A\n    agents: [auto]\n")
	got, r := p.load(plain)
	want, err := flow.ParseFile(plain)
	if err != nil || !reflect.DeepEqual(got, want) || len(r.Packs) != 0 || len(r.Stages) != 0 {
		t.Fatalf("plain flow: %+v vs %+v (%v), resolved %+v", got, want, err, r)
	}
	out := t.TempDir()
	if err := Record(out, r, nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Errorf("a plain flow wrote %v", entries)
	}

	for name, content := range map[string]string{
		"invalid":  "name: bad\nstages:\n  - id: a\n    name: A\n",
		"not yaml": "name: [\n",
		"missing":  "",
	} {
		path := filepath.Join(p.root, "flows", name+".yaml")
		if content != "" {
			path = p.flow(name+".yaml", content)
		}
		r, err := p.resolve(path)
		if err != nil {
			t.Fatalf("%s: resolve: %v", name, err)
		}
		_, gotErr := Parse(r)
		_, wantErr := flow.ParseFile(path)
		if gotErr == nil || wantErr == nil || gotErr.Error() != wantErr.Error() {
			t.Errorf("%s: error %v, want the parser's %v", name, gotErr, wantErr)
		}
	}
}

// Within one afm run the packs stay the snapshots taken at start: an edited pack folder is not read again, and a
// source the run did not start with needs a restart.
func TestResolvePinnedKeepsTheRecordedSnapshots(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	_, start := p.load(path)
	writeFile(t, filepath.Join(p.root, "packs", "review"), "scripts/gate.sh", "#!/bin/sh\nexit 1\n")

	r, err := ResolvePinned(path, start)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(r)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Packs, start.Packs) || !strings.HasPrefix(stageByID(t, f, "review").Verify.Steps[0].Run, "bash "+start.Packs[0].Snapshot.Dir) {
		t.Errorf("pinned packs %+v, want %+v", r.Packs, start.Packs)
	}
	if fresh, err := p.resolve(path); err != nil || fresh.Packs[0].Snapshot == start.Packs[0].Snapshot {
		t.Errorf("a fresh resolution must see the edit: %+v %v", fresh.Packs, err)
	}

	writeReviewPack(t, filepath.Join(p.root, "other", "review"), "1.0.0")
	_, err = ResolvePinned(p.flow("alpha.yaml", strings.Replace(alphaFlow, "../packs/review", "../other/review", 1)), start)
	wantErr(t, err, `stage "review"`, "restart")
}

// Refs that YAML reads as one number are two tags: within one afm run 1.10 after 1.1 needs a restart, while the same
// tag quoted is still the pack the run started with.
func TestResolvePinnedTellsRefsThatReadAsOneNumber(t *testing.T) {
	g := newGitPacks(t)
	g.tag(t, "1.1", g.first)
	g.tag(t, "1.10", g.second)
	p := newProject(t)
	flowText := "name: g\nstages:\n  - use: {git: '" + g.url + "', ref: %s, path: packs/review}\n    id: review\n"
	path := p.flow("g.yaml", fmt.Sprintf(flowText, "1.1"))
	_, start := p.load(path)

	p.flow("g.yaml", fmt.Sprintf(flowText, "'1.1'"))
	if r, err := ResolvePinned(path, start); err != nil || !reflect.DeepEqual(r.Packs, start.Packs) {
		t.Errorf("the quoted tag: packs %+v, %v; want %+v", r.Packs, err, start.Packs)
	}
	p.flow("g.yaml", fmt.Sprintf(flowText, "1.10"))
	_, err := ResolvePinned(path, start)
	wantErr(t, err, `stage "review"`, "restart")
}

func TestResolveWithinKeepsLocalPacksInsideAPipeline(t *testing.T) {
	p := newProject(t)
	path := p.flow("alpha.yaml", alphaFlow)
	_, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Within: filepath.Join(p.root, "flows")})
	wantErr(t, err, `stage "review"`, "the pack is outside the pipeline package")
	if _, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Within: p.root}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRejectsSkillsDirOutsideThePack(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "sk"), "sk", "", "  name: S\n  agents: [auto]\n  skills_dir: skills\n")
	err := p.loadErr(p.flow("s.yaml", "name: s\nstages:\n  - use: ../packs/sk\n    id: s\n"))
	wantErr(t, err, `stage "s"`, "skills_dir", "not a directory in the package")
}

// Record writes the expanded flow, which the parser reads back to the same flow.
func TestRecordWritesTheExpandedFlow(t *testing.T) {
	p := newProject(t)
	f, r := p.load(p.flow("alpha.yaml", alphaFlow))
	dir := t.TempDir()
	if err := Record(dir, r, nil); err != nil {
		t.Fatal(err)
	}
	back, err := flow.ParseFile(filepath.Join(dir, ResolvedFile))
	if err != nil || !reflect.DeepEqual(back, f) {
		t.Fatalf("recorded flow %+v (%v), want %+v", back, err, f)
	}
}

func TestParseWithoutPacksRefusesAPackStage(t *testing.T) {
	p := newProject(t)
	_, err := ParseWithoutPacks(p.flow("alpha.yaml", alphaFlow))
	wantErr(t, err, `stage "review"`, "stage pack")
	plain := p.flow("plain.yaml", "name: plain\nstages:\n  - id: a\n    name: A\n    agents: [auto]\n")
	if f, err := ParseWithoutPacks(plain); err != nil || f.Name != "plain" {
		t.Fatalf("plain flow: %+v %v", f, err)
	}
}

// The packs' recipes join the configuration only where it has no command of that name: the flow's side wins.
func TestMergeConfigLetsTheConfigWin(t *testing.T) {
	p := newProject(t)
	_, r := p.load(p.flow("alpha.yaml", alphaFlow))
	var base config.Config
	base.Docker.Agents = map[string]config.AgentRecipe{"review-astra": {Type: "codex", Model: "mine"}}
	cfg := MergeConfig(base, r)
	if got := cfg.Docker.Agents["review-astra"]; got.Model != "mine" {
		t.Errorf("review-astra = %+v, the config's recipe must win", got)
	}
	if got := cfg.Docker.Agents["review-opus"]; got.Model != "opus" {
		t.Errorf("review-opus = %+v, want the pack's", got)
	}
	if len(base.Docker.Agents) != 1 {
		t.Errorf("base was modified: %+v", base.Docker.Agents)
	}
}

func TestResolveRequiresThePackPrefixOnCommands(t *testing.T) {
	p := newProject(t)
	writeFile(t, filepath.Join(p.root, "packs", "review"), "agents.yaml", "docker:\n  agents:\n    astra:\n      type: codex\n")
	err := p.loadErr(p.flow("alpha.yaml", alphaFlow))
	wantErr(t, err, `stage "review"`, `must start with "review-"`)
}

func TestShowPrintsSourcesParamsAndTheExpandedFlow(t *testing.T) {
	p := newProject(t)
	_, r := p.load(p.flow("alpha.yaml", strings.Replace(alphaFlow, "      reviewer_command: review-opus\n", "", 1)))
	var out bytes.Buffer
	Show(&out, r)
	for _, part := range []string{
		`# stage "review": review 1.0.0, local ` + filepath.Join(p.root, "packs", "review"),
		"max_failures=2 (flow)", "reviewer_command=review-astra (default)",
		"from the pack: name, agents, skills_dir, prompt, verify", "from the flow: id, depends_on",
		"- id: review", r.Packs[0].Snapshot.Dir + "/scripts/gate.sh",
	} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("show output lacks %q:\n%s", part, out.String())
		}
	}
}

// A flow read from a pipe cannot be read twice: the parser gets the bytes the check for packs read.
func TestParseReadsAPipeOnlyOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/fd")
	}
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
	p := newProject(t)
	f, _ := p.load(fmt.Sprintf("/dev/fd/%d", r.Fd()))
	if f.Name != "example" || len(f.Stages) != 1 {
		t.Fatalf("flow from a pipe: %q with %d stages, want example with 1", f.Name, len(f.Stages))
	}
}

// An id built from a parameter is recorded, shown and attributed as the stage the parser gets.
func TestResolveRecordsTheExpandedID(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "lang"), "lang", "  lang: {}\n", "  name: Lang\n")
	use := "name: l\nstages:\n  - use: ../packs/lang\n    id: review-${params.lang}\n    with: {lang: ru}\n"
	f, r := p.load(p.flow("l.yaml", use+"    agents: [auto]\n"))
	if got := f.Stages[0].ID; got != "review-ru" {
		t.Fatalf("parsed id %q", got)
	}
	if !reflect.DeepEqual(r.Packs[0].Stages, []string{"review-ru"}) || r.Stages[0].ID != "review-ru" {
		t.Errorf("provenance %+v, stages %+v: want the expanded id", r.Packs, r.Stages)
	}
	err := p.loadErr(p.flow("l.yaml", use))
	wantErr(t, err, `stage "review-ru": must have planning agent`, `stage "review-ru" comes from stage pack lang 1.0.0`)
}

// A pack's library lies in the pack: an absolute path, the pack's own included, must be a directory of the snapshot.
func TestResolvePinsPackSkillsDirsInsideTheSnapshot(t *testing.T) {
	p := newProject(t)
	outside := t.TempDir()
	for _, dir := range []string{"${pack.dir}/missing", outside} {
		writeStagePack(t, filepath.Join(p.root, "packs", "sk"), "sk", "", "  name: S\n  agents: [auto]\n  skills_dir: "+dir+"\n")
		err := p.loadErr(p.flow("s.yaml", "name: s\nstages:\n  - use: ../packs/sk\n    id: s\n"))
		wantErr(t, err, `stage "s"`, "skills_dir", "stage pack")
	}
	writeStagePack(t, filepath.Join(p.root, "packs", "sk"), "sk", "", "  name: S\n  agents: [auto]\n  skills_dir: ${pack.dir}/scripts\n")
	f, r := p.load(p.flow("s.yaml", "name: s\nstages:\n  - use: ../packs/sk\n    id: s\n"))
	if got, want := string(f.Stages[0].SkillsDir), filepath.Join(r.Packs[0].Snapshot.Dir, "scripts"); got != want {
		t.Errorf("skills_dir = %q, want %q", got, want)
	}
}

// Only the fields the final stage takes from the pack are pinned: a field the flow replaces is not checked.
func TestResolveDoesNotPinWhatTheFlowReplaces(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "sk"), "sk", "", `  name: S
  agents: [auto]
  skills_dir: optional-skills
  assistants:
    - {profile: qa, skills_dir: helper-skills}
`)
	own := t.TempDir()
	f, _ := p.load(p.flow("s.yaml", "name: s\nstages:\n  - use: ../packs/sk\n    id: s\n    skills_dir: "+own+
		"\n    assistants:\n      - {profile: qa}\n"))
	if s := f.Stages[0]; string(s.SkillsDir) != own || len(s.Assistants) != 1 || s.Assistants[0].SkillsDir != "" {
		t.Errorf("stage %+v: the flow's fields replace the pack's", s)
	}
}

// An error without a line or a stage id is traced to the pack stage that fails to decode.
func TestResolveAttributesAnErrorWithoutAPosition(t *testing.T) {
	p := newProject(t)
	err := p.loadErr(p.flow("alpha.yaml", alphaFlow+"    verify: []\n"))
	wantErr(t, err, "step list must not be empty", `stage "review" comes from stage pack review 1.0.0`, "from the flow: id, depends_on, verify")
}

// A line after the last pack stage belongs to the flow, not to that stage.
func TestResolveDoesNotBlameAPackForATopLevelError(t *testing.T) {
	p := newProject(t)
	err := p.loadErr(p.flow("alpha.yaml", alphaFlow+"max_parallel: lots\n"))
	if err == nil || strings.Contains(err.Error(), "comes from stage pack") {
		t.Fatalf("error %v: a top-level field is not the pack's", err)
	}
}

// The printed flow stays one YAML document: multi-line values and a file without a final newline do not leak out of
// the comments.
func TestShowIsOneYAMLDocument(t *testing.T) {
	p := newProject(t)
	writeStagePack(t, filepath.Join(p.root, "packs", "focus"), "focus", "  focus: {}\n", "  name: Focus\n  agents: [auto]\n  prompt: Look at ${params.focus}.\n")
	for name, content := range map[string]string{
		"multi-line parameter": "name: f\nstages:\n  - use: ../packs/focus\n    id: focus\n    with:\n      focus: |\n        first line\n        second: line\n",
		"no final newline":     "name: f\nstages:\n  - id: a\n    name: A\n    agents: [auto]",
		// A line break added after the last line would become part of the script.
		"block scalar without a final newline": "name: f\nstages:\n  - id: a\n    script: |\n      echo ok",
	} {
		t.Run(name, func(t *testing.T) {
			_, r := p.load(p.flow("f.yaml", content))
			var out bytes.Buffer
			Show(&out, r)
			var got, want any
			if err := yaml.Unmarshal(r.Bytes(), &want); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(out.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("output is not the flow (%v):\n%s", err, out.String())
			}
		})
	}
}

// A symlink to a plain flow is parsed from its path, as before: no copy of the flow is written for the parser.
func TestParseReadsASymlinkedFlowFromItsPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	p := newProject(t)
	target := p.flow("plain.yaml", "name: example\nstages:\n  - id: a\n    name: A\n    agents: [auto]\n")
	link := filepath.Join(p.root, "link.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	// A temporary directory that is a file makes any copy fail.
	t.Setenv("TMPDIR", target)
	if f, _ := p.load(link); f.Name != "example" || len(f.Stages) != 1 {
		t.Fatalf("flow through a symlink: %q with %d stages, want example with 1", f.Name, len(f.Stages))
	}
}

// A null the parser rejects after decoding names no stage and no line: it is traced to the pack stage that has it,
// and a top-level one to no pack.
func TestResolveAttributesANullTheParserRejectsLater(t *testing.T) {
	p := newProject(t)
	for _, field := range []string{"budget", "skills_dir"} {
		err := p.loadErr(p.flow("alpha.yaml", alphaFlow+"    "+field+": null\n"))
		wantErr(t, err, field+" must not be", "null", `stage "review" comes from stage pack review 1.0.0`, "from the flow: id, depends_on, "+field)

		err = p.loadErr(p.flow("alpha.yaml", field+": null\n"+alphaFlow))
		if err == nil || !strings.Contains(err.Error(), field+" must not be") || strings.Contains(err.Error(), "comes from stage pack") {
			t.Fatalf("top-level %s: null: error %v, want the parser's error without a pack", field, err)
		}
	}
}

// When a plain stage before a pack stage has the same fault, the parser names the plain one, and so does afm.
func TestResolveAttributesOnlyTheStageTheParserRejected(t *testing.T) {
	p := newProject(t)
	src := strings.Replace(alphaFlow, "    agents: [auto]\n", "    agents: [auto]\n    budget: null\n", 1) + "    budget: null\n"
	err := p.loadErr(p.flow("alpha.yaml", src))
	if err == nil || !strings.Contains(err.Error(), "must not be null") || strings.Contains(err.Error(), "comes from stage pack") {
		t.Fatalf("error %v: the parser rejected the plain stage first", err)
	}
}

// A pack stage that takes a field through an anchor of another stage is still traced: alone, it keeps the value.
func TestResolveAttributesAStageThatUsesAnAnchorOfAnother(t *testing.T) {
	p := newProject(t)
	src := strings.Replace(alphaFlow, "    agents: [auto]\n", "    agents: &workers [auto]\n", 1) + "    agents: *workers\n"
	for _, fault := range []string{"budget: null", "verify: []"} {
		err := p.loadErr(p.flow("alpha.yaml", src+"    "+fault+"\n"))
		wantErr(t, err, `stage "review" comes from stage pack review 1.0.0`,
			"from the flow: id, depends_on, agents, "+strings.SplitN(fault, ":", 2)[0])
	}
}

// An alias bomb is not expanded for the attribution: the copy stops at its node limit.
func TestExpandAliasesStopsAtTheNodeLimit(t *testing.T) {
	var doc yaml.Node
	bomb := "a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i <= 9; i++ {
		bomb += fmt.Sprintf("a%d: &a%d [*a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d]\n", i, i,
			i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	if err := yaml.Unmarshal([]byte(bomb), &doc); err != nil {
		t.Fatal(err)
	}
	if got := withAliasesExpanded(doc.Content[0]); got != nil {
		t.Fatal("an alias bomb was expanded")
	}
}
