package runreport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/agentjobs"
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
