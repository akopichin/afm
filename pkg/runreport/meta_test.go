package runreport

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/agentjobs"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// appendTask journals a helper task of a stage after the events writeEvents wrote.
func appendTask(t *testing.T, runDir, taskID, title string, seq uint64) {
	t.Helper()
	record := map[string]any{
		"seq": seq, "time": fixtureStart.Add(time.Hour), "kind": "task_created", "schema_version": 1,
		"actor":   map[string]any{"kind": "system"},
		"target":  map[string]any{"task_id": taskID, "stage_id": "build"},
		"payload": map[string]any{"profile_id": "reviewer", "title": title, "scope": "stage", "created_by": "user"},
	}
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	appendRaw(t, filepath.Join(runDir, "events.jsonl"), string(line)+"\n")
}

func TestLoadTakesTheAnalyticsMetaFromTheEngine(t *testing.T) {
	_, runDir, _ := newAfmRoot(t, "flow-20261101-100000-aaaa", "build", "test")

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var stages []string
	for _, s := range src.Meta.Stages {
		stages = append(stages, s.ID)
	}
	if !slices.Equal(stages, []string{"build", "test"}) {
		t.Errorf("meta stages = %v, want the stages of the journal", stages)
	}
	if got := src.Meta.Stages[0].StartedAt; !got.Equal(fixtureStart.Add(time.Second)) {
		t.Errorf("first start of build = %v", got)
	}
	if !slices.ContainsFunc(src.Meta.Agents, func(a accounting.AgentMeta) bool {
		return a.ID == "side:flow-20261101-100000-aaaa" && a.Kind == accounting.AgentKindAssistant
	}) {
		t.Errorf("meta agents %+v lack the Assistant", src.Meta.Agents)
	}
	if !src.Meta.LiveSince.IsZero() {
		t.Errorf("LiveSince = %v, an offline read has nothing alive", src.Meta.LiveSince)
	}
}

// titleOfHelper is the title the Meta of the run gives the helper task appended by appendTask.
func titleOfHelper(t *testing.T, src *Sources) string {
	t.Helper()
	i := slices.IndexFunc(src.Meta.Agents, func(a accounting.AgentMeta) bool { return a.ID == "helper:t-helper" })
	if i < 0 {
		t.Fatalf("meta agents %+v lack the helper", src.Meta.Agents)
	}
	return src.Meta.Agents[i].Title
}

// projectRun is a run at <project>/.afm/runs/<id> of a project whose .afm holds files, with a helper task whose
// title carries the secret.
func projectRun(t *testing.T, files map[string]string, secret string) (root, runDir string) {
	t.Helper()
	root = t.TempDir()
	runDir = filepath.Join(root, ".afm", "runs", "flow-20261101-100000-aaaa")
	writeEvents(t, runDir, "build")
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, ".afm", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	appendTask(t, runDir, "t-helper", "Review with "+secret, 5)
	return root, runDir
}

// A title is masked with what the run's own project knows, whichever project the reader stands in.
func TestLoadMasksTaskTitlesWithTheSecretsOfTheRunsProject(t *testing.T) {
	const secret = "s3cr3t-value-1234"
	_, runDir := projectRun(t, map[string]string{"secrets.env": "API_TOKEN=" + secret + "\n"}, secret)
	elsewhere := t.TempDir()

	for name, opts := range map[string]LoadOptions{"no root": {}, "root of another project": {AfmRoot: elsewhere}} {
		src, err := Load(runDir, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if title := titleOfHelper(t, src); strings.Contains(title, secret) {
			t.Errorf("%s: helper title %q carries the project's secret", name, title)
		}
	}
}

// The hooks of the configuration name secrets by reference; their values are masked as in a live run.
func TestLoadMasksTaskTitlesWithTheSecretsOfTheConfiguredHooks(t *testing.T) {
	const secret = "hook-only-value-5678"
	secretFile := filepath.Join(t.TempDir(), "hook-token")
	if err := os.WriteFile(secretFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := "hooks:\n  - id: notify\n    events: all\n    command: ./notify.sh\n    env:\n      NOTIFY_TOKEN: \"file:" + secretFile + "\"\n"
	_, runDir := projectRun(t, map[string]string{"config.yaml": config}, secret)

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if title := titleOfHelper(t, src); strings.Contains(title, secret) {
		t.Errorf("helper title %q carries the value a hook references", title)
	}
}

// secretFile holds value, the way a hook references a secret: by file:<path>.
func secretFile(t *testing.T, value string) lifecyclehooks.SecretRef {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook-token")
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return lifecyclehooks.SecretRef("file:" + path)
}

func notifyHook(ref lifecyclehooks.SecretRef) lifecyclehooks.Hook {
	return lifecyclehooks.Hook{
		ID: "notify", Events: lifecyclehooks.EventSelector{All: true}, Command: "./notify.sh",
		Env: map[string]lifecyclehooks.SecretRef{"NOTIFY_TOKEN": ref},
	}
}

// A hook of a stage names its secret only in the run's stored stage definitions; a live run masks it.
func TestLoadMasksTaskTitlesWithTheSecretsOfAStageHook(t *testing.T) {
	const secret = "stage-hook-value-9012"
	_, runDir := projectRun(t, nil, secret)
	stages := []flow.Stage{{ID: "build", Hooks: []lifecyclehooks.Hook{notifyHook(secretFile(t, secret))}}}
	data, err := json.Marshal(stages)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "graph_registry.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if title := titleOfHelper(t, src); strings.Contains(title, secret) {
		t.Errorf("helper title %q carries the value a stage hook references", title)
	}
}

// makeWritable lets the test remove a tree of read-only snapshots.
func makeWritable(root string) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o755) //nolint:gosec // the test owns this tree and only reopens it for removal
		}
		return nil
	})
}

// pipelineRun is a run of a pipeline whose snapshot flow declares the stages in order, a hook and, unless packStage is
// "", a stage of that id from a stage pack of the package. The run's journal holds build and test, no stage order.
func pipelineRun(t *testing.T, order []string, flowHook lifecyclehooks.Hook, optionsYAML, packStage string) (root, runDir string) {
	t.Helper()
	pkgDir := t.TempDir()
	var yamlStages string
	for _, id := range order {
		yamlStages += "  - id: " + id + "\n    agents: [auto]\n    command: ./run.sh\n"
	}
	manifestYAML := "schema_version: 2\nname: demo-pipe\nversion: 1.0.0\nentrypoint: flow.yaml\n"
	files := map[string]string{}
	if packStage != "" {
		manifestYAML += "resources: [packs]\n"
		yamlStages += "  - use: ./packs/review\n    id: " + packStage + "\n"
		files["packs/review/stage.yaml"] = "schema_version: 2\nkind: stage\nname: review\nversion: 1.0.0\nstage:\n  name: Review\n  agents: [auto]\n"
	}
	files[pipeline.ManifestFile] = manifestYAML
	files["flow.yaml"] = "name: f\nhooks:\n  - id: notify\n    events: all\n    command: ./notify.sh\n    env:\n      NOTIFY_TOKEN: \"" +
		string(flowHook.Env["NOTIFY_TOKEN"]) + "\"\nstages:\n" + yamlStages
	for name, content := range files {
		path := filepath.Join(pkgDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := pipeline.LoadManifest(pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Cleanup(func() { makeWritable(cache); _ = os.RemoveAll(cache) }) // a snapshot is read-only
	snap, err := pipeline.BuildSnapshot(pkgDir, manifest, cache)
	if err != nil {
		t.Fatal(err)
	}

	runID := "flow-20261101-100000-aaaa"
	root = t.TempDir()
	runDir = filepath.Join(root, ".afm", "runs", runID)
	writeEvents(t, runDir, "build", "test")
	binding := pipeline.Binding{
		RunID: runID, RunName: "flow", SnapshotDir: snap.Dir, ContentSHA256: snap.SHA256,
		Package: pipeline.PackageRef{Name: "demo-pipe", Version: "1.0.0"}, Source: pipeline.Source{Kind: pipeline.SourceLocal, Location: pkgDir},
	}
	if optionsYAML != "" {
		path := filepath.Join(t.TempDir(), "options.yaml")
		if err := os.WriteFile(path, []byte(optionsYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		ref, _, err := pipeline.LoadOptions(path)
		if err != nil {
			t.Fatal(err)
		}
		binding.Options = &ref
	}
	if err := pipeline.WriteBinding(pipeline.BindingsDir(root), binding); err != nil {
		t.Fatal(err)
	}
	return root, runDir
}

// A run with no stage order of its own reads it from its flow, as the live run does; the flow is the pipeline
// snapshot of the run's binding.
func TestLoadOfAPipelineRunOrdersItsStagesByTheFlow(t *testing.T) {
	_, runDir := pipelineRun(t, []string{"test", "build"}, notifyHook("env:UNSET"), "", "")

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var stages []string
	for _, s := range src.Meta.Stages {
		stages = append(stages, s.ID)
	}
	if !slices.Equal(stages, []string{"test", "build"}) {
		t.Errorf("meta stages = %v, want the flow's order test, build", stages)
	}
}

// The hook of a pipeline's flow masks its secret as it does in the live run.
func TestLoadMasksTaskTitlesWithTheSecretsOfTheFlowHook(t *testing.T) {
	const hookValue = "flow-hook-value-3456"
	root, runDir := pipelineRun(t, []string{"build", "test"}, notifyHook(secretFile(t, hookValue)), "", "")
	appendTask(t, runDir, "t-helper", "Review with "+hookValue, 5)

	src, err := Load(runDir, LoadOptions{AfmRoot: root})
	if err != nil {
		t.Fatal(err)
	}

	if title := titleOfHelper(t, src); strings.Contains(title, hookValue) {
		t.Errorf("helper title %q carries the value the flow hook references", title)
	}
}

// A plain flow file declares its hooks nowhere but itself, so the run records their secret references at its start,
// and the report masks the titles with them. The record holds references, never values.
func TestLoadMasksTaskTitlesWithTheSecretsOfAPlainFlowHook(t *testing.T) {
	const hookValue = "plain-flow-hook-value-7890"
	ref := secretFile(t, hookValue)
	_, runDir := projectRun(t, nil, hookValue)
	if err := WriteHookRefs(runDir, []lifecyclehooks.RegisteredHook{{Hook: notifyHook(ref)}}); err != nil {
		t.Fatal(err)
	}

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if title := titleOfHelper(t, src); strings.Contains(title, hookValue) {
		t.Errorf("helper title %q carries the value a plain flow's hook references", title)
	}
	recorded, err := os.ReadFile(filepath.Join(runDir, hookRefsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(recorded), hookValue) || !strings.Contains(string(recorded), string(ref)) {
		t.Errorf("record %s: want the reference %s and no value", recorded, ref)
	}
}

// The options file a pipeline run was started with adds recipes whose secrets a live run masks; the report assembles
// the same configuration, and ignores an options file that has changed since.
func TestLoadMasksTaskTitlesWithTheSecretsOfThePipelineOptions(t *testing.T) {
	const secret = "options-recipe-value-2468"
	options := "docker:\n  agents:\n    mine:\n      type: claude\n      model: m\n      auth: {from: \"" +
		string(secretFile(t, secret)) + "\", to: \"env:ANTHROPIC_API_KEY\"}\n"
	root, runDir := pipelineRun(t, []string{"build", "test"}, notifyHook("env:UNSET"), options, "")
	appendTask(t, runDir, "t-helper", "Review with "+secret, 5)

	src, err := Load(runDir, LoadOptions{AfmRoot: root})
	if err != nil {
		t.Fatal(err)
	}

	if title := titleOfHelper(t, src); strings.Contains(title, secret) {
		t.Errorf("helper title %q carries the value an options recipe references", title)
	}
}

// A pipeline whose flow uses a stage pack keeps the configuration of its package and options: the report reads the
// flow only from what the run recorded, and the masking does not depend on it.
func TestLoadOfAPipelineRunWithAStagePack(t *testing.T) {
	const secret = "options-recipe-value-1357"
	options := "docker:\n  agents:\n    mine:\n      type: claude\n      model: m\n      auth: {from: \"" +
		string(secretFile(t, secret)) + "\", to: \"env:ANTHROPIC_API_KEY\"}\n"
	root, runDir := pipelineRun(t, []string{"build", "test"}, notifyHook("env:UNSET"), options, "review")
	appendTask(t, runDir, "t-helper", "Review with "+secret, 5)

	src, err := Load(runDir, LoadOptions{AfmRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if title := titleOfHelper(t, src); strings.Contains(title, secret) {
		t.Errorf("helper title %q carries the value an options recipe references", title)
	}

	// The expanded flow the run recorded gives the stage order, as the snapshot's flow does for a run without packs.
	recorded := "name: f\nstages:\n  - id: test\n    agents: [auto]\n  - id: build\n    agents: [auto]\n"
	if err := os.WriteFile(filepath.Join(runDir, stagepack.ResolvedFile), []byte(recorded), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err = Load(runDir, LoadOptions{AfmRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	var stages []string
	for _, s := range src.Meta.Stages {
		stages = append(stages, s.ID)
	}
	if !slices.Equal(stages, []string{"test", "build"}) {
		t.Errorf("meta stages = %v, want the recorded flow's order test, build", stages)
	}
}

// The recipes of the stage packs a run recorded join the configuration as in the live run, so a value their auth
// references is masked too, from the run's record alone: the snapshots may be gone from the cache.
func TestLoadMasksTaskTitlesWithTheSecretsOfAStagePackRecipe(t *testing.T) {
	const recipeValue = "pack-recipe-value-8642"
	t.Setenv("REVIEW_PACK_TOKEN", recipeValue)
	root, runDir := projectRun(t, nil, recipeValue)
	pack := filepath.Join(root, "packs", "review")
	for name, content := range map[string]string{
		stagepack.ManifestFile: "schema_version: 2\nkind: stage\nname: review\nversion: 1.0.0\nagents: agents.yaml\nstage:\n  name: Review\n  agents: [auto]\n  command: review-mine\n",
		"agents.yaml": "docker:\n  agents:\n    review-mine:\n      type: claude\n      model: m\n" +
			"      auth: {from: \"env:REVIEW_PACK_TOKEN\", to: \"env:ANTHROPIC_API_KEY\"}\n",
		"flow.yaml": "name: flow\nstages:\n  - use: .\n    id: review\n",
	} {
		if err := os.MkdirAll(pack, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pack, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache := t.TempDir()
	t.Cleanup(func() { makeWritable(cache) })
	r, err := stagepack.Resolve(t.Context(), filepath.Join(pack, "flow.yaml"), stagepack.Options{CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	if err := stagepack.Record(runDir, r, nil); err != nil {
		t.Fatal(err)
	}
	makeWritable(cache)
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}

	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if title := titleOfHelper(t, src); strings.Contains(title, recipeValue) {
		t.Errorf("helper title %q carries the value a stage pack recipe references", title)
	}
}

// A run outside <project>/.afm/runs has no project of its own, so the reader's is used.
func TestLoadMasksTaskTitlesOfARunOutsideAProjectWithTheGivenRoot(t *testing.T) {
	const secret = "s3cr3t-value-1234"
	root, runDir := projectRun(t, map[string]string{"secrets.env": "API_TOKEN=" + secret + "\n"}, secret)
	moved := filepath.Join(t.TempDir(), "runs", filepath.Base(runDir))
	if err := os.CopyFS(moved, os.DirFS(runDir)); err != nil {
		t.Fatal(err)
	}

	for name, opts := range map[string]LoadOptions{"with the root": {AfmRoot: root}, "without": {}} {
		src, err := Load(moved, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if masked := !strings.Contains(titleOfHelper(t, src), secret); masked != (name == "with the root") {
			t.Errorf("%s: masked = %v", name, masked)
		}
	}
}

func TestBuildFactsKeepsAssistantOutsideRunTotal(t *testing.T) {
	_, runDir, sideDir := newAfmRoot(t, "flow-20261101-100000", "build")
	writeJobs(t, runDir, agentjobs.JobMeta{JobID: "j1", StageID: "build", AgentID: "stage:build", AgentKind: accounting.AgentKindStage})
	writeJobs(t, sideDir, agentjobs.JobMeta{JobID: "a1", AgentID: "side:flow-20261101-100000", AgentKind: accounting.AgentKindAssistant})
	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}

	sel := buildFacts(src).Select(accounting.Filter{Scope: accounting.FilterAll}, src.AsOf)

	if got := sel.Totals().Jobs; got != 1 {
		t.Errorf("run total jobs = %d, want only the stage job", got)
	}
	if out := sel.Outside(); out == nil || out.Jobs != 1 {
		t.Errorf("outside the run total = %+v, want the Assistant job", out)
	}
}
