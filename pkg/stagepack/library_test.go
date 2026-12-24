package stagepack

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/internal/testenv"
)

// writeLibraryPack lays out the pack name in the library folder dir; its stage echoes text.
func writeLibraryPack(t *testing.T, dir, name, text string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), ManifestFile, "schema_version: 2\nkind: stage\nname: "+name+
		"\nversion: 1.0.0\ndescription: Pack "+name+"\nstage: {script: echo "+text+"}\n")
}

// newLibrary is a project with a library of the packs brew and roast in stages/, next to flows/.
func newLibrary(t *testing.T) (project, string) {
	t.Helper()
	p := newProject(t)
	dir := filepath.Join(p.root, "stages")
	for _, name := range []string{"brew", "roast"} {
		writeLibraryPack(t, dir, name, "first")
	}
	return p, dir
}

func libraryFlow(entries string) string {
	return "name: lib\ntemplates_from:\n" + entries + plannedStages
}

func wantTemplates(t *testing.T, f *flow.Flow, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for name, tpl := range f.Templates {
		got[name] = strings.TrimPrefix(tpl.Script, "echo ")
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("templates %v, want %v", got, want)
	}
}

// Every folder right under the library that holds stage.yaml is a template named after the folder, exactly as if the
// flow had declared it with use; anything else there is not looked at.
func TestALibraryGivesATemplatePerPack(t *testing.T) {
	p, dir := newLibrary(t)
	writeFile(t, dir, "README.md", "# stages\n")
	writeFile(t, dir, "shared/notes.md", "no pack\n")
	writeLibraryPack(t, filepath.Join(dir, "shared"), "nested", "nested")

	f, r := p.load(p.flow("lib.yaml", libraryFlow("  - use: ../stages\n")))
	wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
	if len(r.Packs) != 2 || r.Packs[0].Source.Location != filepath.Join(dir, "brew") || r.Packs[0].Snapshot == r.Packs[1].Snapshot {
		t.Errorf("packs %+v, want a record and a snapshot of each", r.Packs)
	}
	declared, _ := p.load(p.flow("declared.yaml", "name: lib\ntemplates:\n  brew: {use: ../stages/brew}\n  roast: {use: ../stages/roast}\n"+plannedStages))
	if !reflect.DeepEqual(f, declared) {
		t.Errorf("flow %+v, want the one that declares both templates: %+v", f, declared)
	}
	if strings.Contains(string(r.Bytes()), keyTemplatesFrom) {
		t.Errorf("the expanded flow still names the library:\n%s", r.Bytes())
	}
}

func TestPickTakesOnlyTheNamedPacks(t *testing.T) {
	p, dir := newLibrary(t)
	writeFile(t, dir, "broken/"+ManifestFile, "not a manifest\n")
	f, r := p.load(p.flow("lib.yaml", "name: lib\ntemplates:\n  own: {script: echo own}\ntemplates_from:\n  - {use: ../stages, pick: [roast]}\n"+plannedStages))
	wantTemplates(t, f, map[string]string{"own": "own", "roast": "first"})
	if len(r.Packs) != 1 {
		t.Errorf("packs %+v: a pack nobody picked was prepared", r.Packs)
	}
}

func TestLibraryMistakesNameTheWayOut(t *testing.T) {
	p, dir := newLibrary(t)
	other := filepath.Join(p.root, "other")
	writeLibraryPack(t, other, "roast", "other")
	if err := os.MkdirAll(filepath.Join(p.root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeStagePack(t, filepath.Join(p.root, "needy", "ask"), "ask", "  topic: {}\n", "  script: echo ${params.topic}\n")
	writeStagePack(t, filepath.Join(p.root, "planned", "planner"), "planner", "", "  agents: [planning]\n  plan: plan.md\n")
	writeFile(t, filepath.Join(p.root, "broken", "typo"), ManifestFile, "kind: stage\n")

	for name, c := range map[string]struct {
		flow string
		want []string
	}{
		"unknown pick":     {libraryFlow("  - {use: ../stages, pick: [roast, grind]}\n"), []string{"templates_from[0]", "local " + dir, `"grind"`, "brew, roast"}},
		"no packs":         {libraryFlow("  - use: ../empty\n"), []string{"templates_from[0]", filepath.Join(p.root, "empty"), ManifestFile}},
		"missing folder":   {libraryFlow("  - use: ../none\n"), []string{"templates_from[0]", filepath.Join(p.root, "none")}},
		"two libraries":    {libraryFlow("  - use: ../stages\n  - use: ../other\n"), []string{"templates_from[1]", `"roast"`, "templates_from[0]", "pick"}},
		"declared as well": {"name: l\ntemplates:\n  brew: {agents: [auto]}\n" + strings.TrimPrefix(libraryFlow("  - use: ../stages\n"), "name: lib\n"), []string{"templates_from[0]", `"brew"`, "templates", "pick"}},
		"picked twice":     {libraryFlow("  - {use: ../stages, pick: [brew, brew]}\n"), []string{"templates_from[0]", "pick", `"brew"`}},
		"required parameter": {libraryFlow("  - use: ../needy\n"), []string{`stage "templates/ask"`, "stage pack ask 1.0.0", "with.topic is required",
			"comes from templates_from[0]", "pick", "use and with"}},
		"broken pack":    {libraryFlow("  - use: ../broken\n"), []string{`stage "templates/typo"`, filepath.Join(p.root, "broken", "typo"), "comes from templates_from[0]", "pick"}},
		"not a template": {libraryFlow("  - use: ../planned\n"), []string{"a template cannot set plan", "stage pack planner 1.0.0", "comes from templates_from[0]", "pick"}},
		"with":           {libraryFlow("  - {use: ../stages, with: {a: b}}\n"), []string{"templates_from[0].with", "declare the template"}},
		"null templates": {"name: l\ntemplates:\n" + strings.TrimPrefix(libraryFlow("  - use: ../stages\n"), "name: lib\n"), []string{"templates must be an object"}},
		"merged templates": {"name: l\nbase: &b\n  templates: {own: {agents: [auto]}}\n<<: *b\n" + strings.TrimPrefix(libraryFlow("  - use: ../stages\n"), "name: lib\n"),
			[]string{"templates", "directly"}},
		"unknown key":        {libraryFlow("  - {use: ../stages, picks: [brew]}\n"), []string{"templates_from[0].picks", "unknown key"}},
		"no use":             {libraryFlow("  - {pick: [brew]}\n"), []string{"templates_from[0]", "use is required"}},
		"null use":           {libraryFlow("  - use: ~\n"), []string{"templates_from[0]", "empty"}},
		"git without ref":    {libraryFlow("  - use: {git: 'https://example.com/s.git'}\n"), []string{"templates_from[0]", "ref is required"}},
		"not a list":         {"name: l\ntemplates_from: {use: ../stages}\n" + plannedStages, []string{"templates_from", "list"}},
		"null":               {"name: l\ntemplates_from:\n" + plannedStages, []string{"templates_from", "list"}},
		"entry":              {libraryFlow("  - ../stages\n"), []string{"templates_from[0]", "mapping"}},
		"use twice":          {libraryFlow("  - {use: ../stages, use: ../other}\n"), []string{"templates_from[0].use", "twice"}},
		"pick twice":         {libraryFlow("  - {use: ../stages, pick: [brew], pick: [roast]}\n"), []string{"templates_from[0].pick", "twice"}},
		"git twice":          {libraryFlow("  - use: {git: 'https://example.com/a.git', git: 'https://example.com/b.git', ref: v1}\n"), []string{"templates_from[0]", `"git" already defined`}},
		"libraries twice":    {libraryFlow("  - use: ../stages\n") + "templates_from: [{use: ../other}]\n", []string{`"templates_from" already defined`}},
		"undecodable flow":   {libraryFlow("  - use: ../stages\n") + "  - {id: more, agents: [auto], x-note: 1, x-note: 2}\n", []string{`"x-note" already defined`}},
		"pick with a null":   {libraryFlow("  - {use: ../stages, pick: [brew, ~]}\n"), []string{"templates_from[0].pick", "list of names"}},
		"pick with a number": {libraryFlow("  - {use: ../stages, pick: [brew, 7]}\n"), []string{"templates_from[0].pick", "list of names"}},
		"pick with a blank":  {libraryFlow("  - {use: ../stages, pick: ['']}\n"), []string{"templates_from[0].pick", "list of names"}},
		"pick a mapping":     {libraryFlow("  - {use: ../stages, pick: {brew: roast}}\n"), []string{"templates_from[0].pick", "list of names"}},
		"pick with a list":   {libraryFlow("  - {use: ../stages, pick: [[brew]]}\n"), []string{"templates_from[0].pick", "list of names"}},
		"empty pick":         {libraryFlow("  - {use: ../stages, pick: []}\n"), []string{"templates_from[0].pick", "list"}},
		"null pick":          {libraryFlow("  - {use: ../stages, pick: }\n"), []string{"templates_from[0].pick", "list"}},
		"pick a text":        {libraryFlow("  - {use: ../stages, pick: brew}\n"), []string{"templates_from[0].pick", "list"}},
		"merge key":          {"name: l\nbase: &b\n  templates_from: [{use: ../stages}]\n<<: *b\n" + plannedStages, []string{"templates_from", "directly"}},
	} {
		t.Run(name, func(t *testing.T) { wantErr(t, p.loadErr(p.flow("l.yaml", c.flow)), c.want...) })
	}
}

// Names of the library and paths may come from anchors, as anywhere in a flow.
func TestALibraryReadsAliases(t *testing.T) {
	p, _ := newLibrary(t)
	f, _ := p.load(p.flow("lib.yaml", "name: lib\nx-names: &names [brew]\nx-lib: &lib ../stages\ntemplates_from:\n  - {use: *lib, pick: *names}\n"+plannedStages))
	wantTemplates(t, f, map[string]string{"brew": "first"})
	f, _ = p.load(p.flow("whole.yaml", "name: lib\nx-libs: &libs [{use: ../stages}]\ntemplates_from: *libs\n"+plannedStages))
	wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
}

// An empty list takes nothing, and the flow is parsed from its own file.
func TestAnEmptyListOfLibrariesIsAPlainFlow(t *testing.T) {
	p := newProject(t)
	f, r := p.load(p.flow("lib.yaml", "name: lib\ntemplates_from: []\n"+plannedStages))
	if len(f.Templates) != 0 || len(r.Packs) != 0 {
		t.Errorf("templates %v, packs %v", f.Templates, r.Packs)
	}
}

// A pipeline's flow takes a local library only from the pipeline's own snapshot.
func TestAPipelineTakesLibrariesFromItsPackage(t *testing.T) {
	p, _ := newLibrary(t)
	path := p.flow("lib.yaml", libraryFlow("  - use: ../stages\n"))
	_, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Within: filepath.Join(p.root, "flows")})
	wantErr(t, err, "templates_from[0]: library local "+filepath.Join(p.root, "stages"), "it is outside the pipeline package")
	if _, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Within: p.root}); err != nil {
		t.Fatal(err)
	}
}

// gitLibrary is a repository with a library in stages/: tag v1 holds the packs brew and roast.
type gitLibrary struct {
	*gitPacks
}

func newGitLibrary(t *testing.T) gitLibrary {
	t.Helper()
	g := gitLibrary{newGitPacks(t)}
	for _, name := range []string{"brew", "roast"} {
		writeLibraryPack(t, filepath.Join(g.work, "stages"), name, "first")
	}
	g.commitAsV1(t)
	return g
}

// commitAsV1 commits the working tree and moves the tag v1 to it.
func (g gitLibrary) commitAsV1(t *testing.T) string {
	t.Helper()
	testenv.Git(t, g.work, "add", "-A")
	testenv.Git(t, g.work, "commit", "--quiet", "-m", "stages")
	testenv.Git(t, g.work, "tag", "-f", "-a", "-m", "v1", "v1")
	testenv.Git(t, g.work, "push", "--quiet", "--force", "--tags", g.bare, "main")
	return testenv.Git(t, g.work, "rev-parse", "HEAD")
}

func (g gitLibrary) flow(entry string) string {
	return libraryFlow("  - use: {git: '" + g.url + "', ref: v1, path: stages}\n" + entry)
}

// The ref of a library is resolved once: all its packs come from one commit, though the tag moves while they are read.
func TestAGitLibraryTakesAllItsPacksFromOneCommit(t *testing.T) {
	g := newGitLibrary(t)
	want := testenv.Git(t, g.work, "rev-parse", "HEAD")
	p := newProject(t)
	path := p.flow("lib.yaml", g.flow(""))
	doc, _ := parseDoc([]byte(g.flow("")))
	from := Options{CacheRoot: p.cache}.sources(context.Background())
	list := from.library
	from.library = func(use *yaml.Node, flowDir string) (LibraryRecord, error) {
		lib, err := list(use, flowDir)
		for _, name := range []string{"brew", "roast"} {
			writeLibraryPack(t, filepath.Join(g.work, "stages"), name, "moved")
		}
		g.commitAsV1(t)
		return lib, err
	}

	r, err := expandDoc(path, []byte(g.flow("")), doc, from, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTemplates(t, mustParse(t, r), map[string]string{"brew": "first", "roast": "first"})
	for _, rec := range r.Packs {
		if rec.Commit != want || rec.Source.Ref != "v1" || !strings.HasPrefix(rec.Source.Subdir, "stages/") {
			t.Errorf("pack %+v, want ref v1 at commit %s", rec, want)
		}
	}
}

func TestAGitLibraryNamesItsMistakes(t *testing.T) {
	g := newGitLibrary(t)
	p := newProject(t)
	err := p.loadErr(p.flow("lib.yaml", g.flow("    pick: [grind]\n")))
	wantErr(t, err, "templates_from[0]", "git "+g.url+"//stages@v1", `"grind"`, "brew, roast")
	err = p.loadErr(p.flow("lib.yaml", strings.Replace(g.flow(""), "path: stages", "path: none", 1)))
	wantErr(t, err, "templates_from[0]", "git "+g.url+"//none@v1", `"none"`, "commit")
}

// A new run of the same pipeline commit takes the library at the commit the earlier one recorded, new packs left out.
func TestAPinnedLibraryKeepsItsCommit(t *testing.T) {
	g := newGitLibrary(t)
	p := newProject(t)
	path := p.flow("lib.yaml", g.flow(""))
	_, start := p.load(path)
	writeLibraryPack(t, filepath.Join(g.work, "stages"), "brew", "second")
	writeLibraryPack(t, filepath.Join(g.work, "stages"), "grind", "second")
	g.commitAsV1(t)

	r, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Pinned: start.Packs, PinnedLibraries: start.Libraries})
	if err != nil {
		t.Fatal(err)
	}
	wantTemplates(t, mustParse(t, r), map[string]string{"brew": "first", "roast": "first"})
	fresh, _ := p.load(path)
	wantTemplates(t, fresh, map[string]string{"brew": "second", "grind": "second", "roast": "first"})
}

// Within one afm run a library is what the start found: packs added, edited or deleted since are not seen, and one the
// start did not take, or another library, needs a restart.
func TestAReReadKeepsTheLibrariesOfTheStart(t *testing.T) {
	p, dir := newLibrary(t)
	all, picked := libraryFlow("  - use: ../stages\n"), libraryFlow("  - {use: ../stages, pick: [brew]}\n")
	path := p.flow("lib.yaml", all)
	_, start := p.load(path)
	writeLibraryPack(t, dir, "brew", "second")
	writeLibraryPack(t, dir, "grind", "second")
	if err := os.RemoveAll(filepath.Join(dir, "roast")); err != nil {
		t.Fatal(err)
	}

	for name, reread := range map[string]func() (Resolved, error){
		"next cycle":    func() (Resolved, error) { return ResolvePinned(path, start) },
		"budget export": func() (Resolved, error) { return ResolveAgain(path, nil, start) },
	} {
		p.flow("lib.yaml", all)
		r, err := reread()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantTemplates(t, mustParse(t, r), map[string]string{"brew": "first", "roast": "first"})
		if !reflect.DeepEqual(r.Libraries, start.Libraries) {
			t.Errorf("%s: libraries %+v, want %+v for the cycle after it", name, r.Libraries, start.Libraries)
		}
	}
	p.flow("lib.yaml", picked)
	r, err := ResolvePinned(path, start)
	if err != nil {
		t.Fatal(err)
	}
	wantTemplates(t, mustParse(t, r), map[string]string{"brew": "first"})

	_, narrow := p.load(path)
	p.flow("lib.yaml", libraryFlow("  - use: ../stages\n"))
	_, err = ResolvePinned(path, narrow)
	wantErr(t, err, `stage "templates/grind"`, "restart")
	p.flow("lib.yaml", libraryFlow("  - use: ../packs\n"))
	_, err = ResolvePinned(path, start)
	wantErr(t, err, "templates_from[0]", "restart")
}

// A continued run has the templates it recorded, whatever became of its library or of templates_from; what changed is
// reported, a source that cannot be reached is not.
func TestContinueKeepsTheLibraryTemplates(t *testing.T) {
	const entry = "  - use: ../stages\n"
	for name, c := range map[string]struct {
		change  func(t *testing.T, p project, dir string)
		flow    string
		changes map[string]string
	}{
		"nothing": {flow: libraryFlow(entry)},
		"pack edited": {flow: libraryFlow(entry), changes: map[string]string{"templates/brew": "now has other content"},
			change: func(t *testing.T, _ project, dir string) { writeLibraryPack(t, dir, "brew", "second") }},
		"pack added": {flow: libraryFlow(entry), changes: map[string]string{"templates/grind": "not part of this run"},
			change: func(t *testing.T, _ project, dir string) { writeLibraryPack(t, dir, "grind", "second") }},
		"pack deleted": {flow: libraryFlow(entry), changes: map[string]string{"templates/roast": "no longer comes from a stage pack in the flow file or its library"},
			change: func(t *testing.T, _ project, dir string) { mustRemove(t, filepath.Join(dir, "roast")) }},
		"library deleted": {flow: libraryFlow(entry),
			change: func(t *testing.T, _ project, dir string) { mustRemove(t, dir) }},
		"library emptied": {flow: libraryFlow(entry), changes: map[string]string{"": ManifestFile},
			change: func(t *testing.T, _ project, dir string) {
				mustRemove(t, filepath.Join(dir, "roast"))
				mustRemove(t, filepath.Join(dir, "brew"))
			}},
		"picked now":          {flow: libraryFlow("  - {use: ../stages, pick: [brew]}\n"), changes: map[string]string{"templates/roast": "no longer comes from"}},
		"unknown pick":        {flow: libraryFlow("  - {use: ../stages, pick: [brew, grind]}\n"), changes: map[string]string{"": `"grind"`}},
		"malformed":           {flow: libraryFlow("  - ../stages\n"), changes: map[string]string{"": "mapping"}},
		"library removed":     {flow: "name: lib\n" + plannedStages, changes: map[string]string{"templates/brew": "no longer", "templates/roast": "no longer"}},
		"declared one by one": {flow: "name: lib\ntemplates:\n  brew: {use: ../stages/brew}\n  roast: {use: ../stages/roast}\n" + plannedStages},
		"another library": {flow: libraryFlow("  - use: ../moved\n"), changes: map[string]string{"templates/brew": "its use in the flow file changed", "templates/roast": "its use in the flow file changed"},
			change: func(t *testing.T, _ project, dir string) {
				if err := os.Rename(dir, filepath.Join(filepath.Dir(dir), "moved")); err != nil {
					t.Fatal(err)
				}
			}},
		"another library out of reach": {flow: libraryFlow("  - use: ../nowhere\n"), changes: map[string]string{"": "nowhere"}},
	} {
		t.Run(name, func(t *testing.T) {
			p, dir := newLibrary(t)
			path := p.flow("lib.yaml", libraryFlow(entry))
			runDir, start := p.startRun(path)
			if c.change != nil {
				c.change(t, p, dir)
			}
			p.flow("lib.yaml", c.flow)

			f, r, err := p.continueRun(path, runDir)
			if err != nil {
				t.Fatalf("continue: %v", err)
			}
			wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
			if strings.Contains(string(r.Bytes()), keyTemplatesFrom) {
				t.Errorf("the expanded flow still names the library:\n%s", r.Bytes())
			}
			if !reflect.DeepEqual(r.Libraries, start.Libraries) || !reflect.DeepEqual(r.Packs, start.Packs) || !reflect.DeepEqual(r.Stages, start.Stages) {
				t.Errorf("libraries %+v packs %+v stages %+v, want the recorded %+v %+v %+v", r.Libraries, r.Packs, r.Stages, start.Libraries, start.Packs, start.Stages)
			}
			wantChanges(t, p.changes(r), c.changes)
			if c.flow == libraryFlow(entry) {
				if _, err := ResolvePinned(path, r); err != nil {
					t.Errorf("the next cycle of the continued run: %v", err)
				}
			}
		})
	}
}

// A broken templates_from says nothing about the templates, but a pack stage that left the flow is still reported.
func TestContinueReportsAGoneStageNextToABrokenLibrary(t *testing.T) {
	p, _ := newLibrary(t)
	path := p.flow("lib.yaml", libraryFlow("  - use: ../stages\n")+"  - {id: extra, use: ../stages/roast}\n")
	runDir, _ := p.startRun(path)
	p.flow("lib.yaml", libraryFlow("  - ../stages\n"))
	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), map[string]string{"extra": "the stage is no longer in the flow file", "": "templates_from[0]: must be a mapping"})
}

func mustRemove(t *testing.T, dir string) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

// A pipeline run stopped before it recorded its stage packs continues on the binding, and the record it gets then holds
// the library. The snapshots are enough for it, and a repository that cannot be reached is no change.
func TestContinueOnTheBindingKeepsALibrary(t *testing.T) {
	g := newGitLibrary(t)
	p := newProject(t)
	path := p.flow("lib.yaml", g.flow(""))
	_, start := p.load(path)
	mustRemove(t, g.bare)
	mustRemove(t, filepath.Join(p.cache, "git"))
	runDir := t.TempDir()

	r, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Pinned: start.Packs, PinnedLibraries: start.Libraries, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), nil)
	if err := Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	_, again, err := p.continueRun(path, runDir)
	if err != nil || !reflect.DeepEqual(again.Libraries, start.Libraries) {
		t.Errorf("libraries %+v, %v; want the recorded %+v", again.Libraries, err, start.Libraries)
	}
}

// A moved tag does not reach a continued run, offline or not; the changed and the new pack are reported.
func TestContinueKeepsAGitLibraryWhoseTagMoved(t *testing.T) {
	g := newGitLibrary(t)
	p := newProject(t)
	path := p.flow("lib.yaml", g.flow(""))
	runDir, start := p.startRun(path)
	writeLibraryPack(t, filepath.Join(g.work, "stages"), "brew", "second")
	writeLibraryPack(t, filepath.Join(g.work, "stages"), "grind", "second")
	moved := g.commitAsV1(t)

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
	wantChanges(t, p.changes(r), map[string]string{"templates/brew": moved[:12], "templates/grind": "not part of this run"})

	mustRemove(t, filepath.Join(g.work, "stages"))
	g.commitAsV1(t)
	_, r, err = p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.changes(r); len(got) == 0 || got[len(got)-1].StageID != "" || !strings.Contains(got[len(got)-1].Text, "templates_from[0]") {
		t.Errorf("changes %+v, want the library that is gone at the new commit", got)
	}

	mustRemove(t, g.bare)
	f, r, err = p.continueRun(path, runDir)
	if err != nil || !reflect.DeepEqual(r.Packs, start.Packs) {
		t.Fatalf("continue without the repository: packs %+v, %v", r.Packs, err)
	}
	wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
	wantChanges(t, p.changes(r), nil)
}

// In the container of a Docker run neither the library nor the host's home is there: the next cycle and a budget
// export still find what the host found.
func TestAHandedOverLibraryIsReadAgainInTheContainer(t *testing.T) {
	p, dir := newLibrary(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Rename(dir, filepath.Join(home, "stages")); err != nil {
		t.Fatal(err)
	}
	path := p.flow("lib.yaml", libraryFlow("  - use: ~/stages\n"))
	_, host := p.load(path)
	handed, err := HandOver(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	taken, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	if err := Record(runDir, taken, nil); err != nil {
		t.Fatal(err)
	}
	continued, err := Resolve(context.Background(), path, Options{CacheRoot: p.cache, Continue: func(string, []string) string { return runDir }})
	if err != nil {
		t.Fatal(err)
	}
	handed, err = HandOver(continued, nil)
	if err != nil {
		t.Fatal(err)
	}
	continuedTaken, err := resolveInContainer(path, handed)
	if err != nil {
		t.Fatal(err)
	}
	for name, start := range map[string]Resolved{"new run": taken, "continued run": continued, "continued run in the container": continuedTaken} {
		for how, reread := range map[string]func() (Resolved, error){
			"next cycle":    func() (Resolved, error) { return ResolvePinned(path, start) },
			"budget export": func() (Resolved, error) { return ResolveAgain(path, nil, start) },
		} {
			r, err := reread()
			if err != nil || !reflect.DeepEqual(r.Packs, host.Packs) || !reflect.DeepEqual(r.Libraries, host.Libraries) {
				t.Errorf("%s, %s: packs %+v, libraries %+v, %v; want the host's %+v, %+v", name, how, r.Packs, r.Libraries, err, host.Packs, host.Libraries)
				continue
			}
			wantTemplates(t, mustParse(t, r), map[string]string{"brew": "first", "roast": "first"})
		}
	}
}

func TestShowNamesThePacksOfALibrary(t *testing.T) {
	p, dir := newLibrary(t)
	_, r := p.load(p.flow("lib.yaml", libraryFlow("  - {use: ../stages, pick: [brew]}\n")))
	var out bytes.Buffer
	Show(&out, r)
	for _, part := range []string{`# stage "templates/brew": brew 1.0.0, local ` + filepath.Join(dir, "brew"), "from the pack: script, description"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("show output lacks %q:\n%s", part, out.String())
		}
	}
	if !slices.Equal(templateNames(mustParse(t, r)), []string{"brew"}) {
		t.Errorf("templates of the expanded flow: %v", templateNames(mustParse(t, r)))
	}
}

// Which list the ordinary stages come from says nothing about the library: its new pack is reported.
func TestContinueReportsALibraryNextToMergedStages(t *testing.T) {
	p, dir := newLibrary(t)
	const text = "name: lib\ncommon: &common\n  stages:\n    - {id: choose, agents: [auto]}\n    - {id: chosen, depends_on: [choose], stages_from: choose/stages.json}\n" +
		"<<: *common\ntemplates_from:\n  - use: ../stages\n"
	path := p.flow("lib.yaml", text)
	runDir, _ := p.startRun(path)
	writeLibraryPack(t, dir, "grind", "second")
	mustRemove(t, filepath.Join(dir, "roast"))

	f, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantTemplates(t, f, map[string]string{"brew": "first", "roast": "first"})
	wantChanges(t, p.changes(r), map[string]string{"templates/grind": "not part of this run", "templates/roast": "no longer comes from"})
}

// newUnreadableLibrary is newLibrary with the folder locked, which cannot be looked into.
func newUnreadableLibrary(t *testing.T) (project, string) {
	t.Helper()
	p, dir := newLibrary(t)
	// A link to itself cannot be followed by any user, unlike a folder without permissions, which root can read.
	if err := os.Symlink("locked", filepath.Join(dir, "locked")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	return p, dir
}

// A folder that cannot be looked into may hold a pack: a start that takes every pack does not go on without it.
func TestAnUnreadableFolderOfALibraryIsNotLeftOut(t *testing.T) {
	p, dir := newUnreadableLibrary(t)
	err := p.loadErr(p.flow("all.yaml", libraryFlow("  - use: ../stages\n")))
	wantErr(t, err, `stage "templates/locked"`, filepath.Join(dir, "locked"), "comes from templates_from[0]", "pick")
	err = p.loadErr(p.flow("named.yaml", libraryFlow("  - {use: ../stages, pick: [locked]}\n")))
	wantErr(t, err, "templates_from[0]", filepath.Join(dir, "locked"))
	f, _ := p.load(p.flow("picked.yaml", libraryFlow("  - {use: ../stages, pick: [brew]}\n")))
	wantTemplates(t, f, map[string]string{"brew": "first"})
}

// For a continued run a folder that cannot be looked into is as unreachable as a missing library: neither the pack
// the run took from it nor one it may hold is a change.
func TestContinueDoesNotReportAnUnreadableFolder(t *testing.T) {
	p, dir := newLibrary(t)
	path := p.flow("lib.yaml", libraryFlow("  - use: ../stages\n"))
	runDir, _ := p.startRun(path)
	mustRemove(t, filepath.Join(dir, "roast"))
	for _, name := range []string{"roast", "other"} {
		if err := os.Symlink(name, filepath.Join(dir, name)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	writeLibraryPack(t, dir, "grind", "second")

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), map[string]string{"templates/grind": "not part of this run"})
}

// A pack folder closed to this user is unreachable too, not deleted or changed.
func TestContinueDoesNotReportAFolderWithoutPermission(t *testing.T) {
	p, dir := newLibrary(t)
	path := p.flow("lib.yaml", libraryFlow("  - use: ../stages\n"))
	runDir, _ := p.startRun(path)
	closed := filepath.Join(dir, "roast")
	closeFolder(t, closed)

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), nil)
	wantErr(t, p.loadErr(path), "templates_from[0]", closed, "pick")
}

// closeFolder takes the permissions of dir away until the test ends.
func closeFolder(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this user reads folders without permissions")
	}
}

// A stage or a template that names its pack itself is still told that the closed folder does not load, whether the
// flow also takes that pack from a library or not.
func TestContinueReportsAClosedPackTheFlowNames(t *testing.T) {
	const stage = "  - {id: extra, use: ../stages/roast}\n"
	for name, c := range map[string]struct {
		flow    string
		changes map[string]string
	}{
		"stage alone":       {"name: s\nstages:\n" + stage, map[string]string{"extra": "no longer loads as a stage pack"}},
		"next to a library": {libraryFlow("  - use: ../stages\n") + stage, map[string]string{"extra": "no longer loads as a stage pack"}},
		"template": {"name: t\ntemplates:\n  own: {use: ../stages/roast}\ntemplates_from:\n  - {use: ../stages, pick: [brew]}\n" + plannedStages,
			map[string]string{"templates/own": "no longer loads as a stage pack"}},
	} {
		t.Run(name, func(t *testing.T) {
			p, dir := newLibrary(t)
			path := p.flow("closed.yaml", c.flow)
			runDir, _ := p.startRun(path)
			closeFolder(t, filepath.Join(dir, "roast"))

			_, r, err := p.continueRun(path, runDir)
			if err != nil {
				t.Fatal(err)
			}
			wantChanges(t, p.changes(r), c.changes)
		})
	}
}

// A closed folder of a library is no change either while the flow's templates_from has a mistake.
func TestContinueDoesNotReportAClosedFolderOfABrokenLibrary(t *testing.T) {
	p, dir := newLibrary(t)
	path := p.flow("lib.yaml", libraryFlow("  - use: ../stages\n"))
	runDir, _ := p.startRun(path)
	closeFolder(t, filepath.Join(dir, "roast"))
	p.flow("lib.yaml", libraryFlow("  - {use: ../stages, pick: [grind]}\n"))

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges(t, p.changes(r), map[string]string{"": `no stage pack "grind"`})
}

// A stage may be called like the key of the libraries: what is said about the one is not taken for the other.
func TestAStageNamedLikeTheLibrariesKeepsItsName(t *testing.T) {
	p, dir := newLibrary(t)
	stage := "  - {id: templates_from, use: ../stages/roast}\n"
	path := p.flow("lib.yaml", libraryFlow("  - {use: ../stages, pick: [brew]}\n")+stage)
	runDir, _ := p.startRun(path)
	writeLibraryPack(t, dir, "roast", "second")
	p.flow("lib.yaml", libraryFlow("  - {use: ../stages, pick: [grind]}\n")+stage)

	_, r, err := p.continueRun(path, runDir)
	if err != nil {
		t.Fatal(err)
	}
	changes := p.changes(r)
	wantChanges(t, changes, map[string]string{"templates_from": "now has other content", "": "templates_from[0]: pick"})
	for _, c := range changes {
		want := c.Text
		if c.StageID != "" {
			want = `stage "templates_from": ` + c.Text
		}
		if c.String() != want {
			t.Errorf("change reads %q, want %q", c, want)
		}
	}
}
