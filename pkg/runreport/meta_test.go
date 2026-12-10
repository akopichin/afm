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

// A title is masked with the secrets of the project at AfmRoot, as the engine masks it for a live run.
func TestLoadMasksTaskTitlesWithTheProjectSecrets(t *testing.T) {
	afm, runDir, _ := newAfmRoot(t, "flow-20261101-100000-aaaa", "build")
	root := filepath.Dir(afm)
	if err := os.MkdirAll(filepath.Join(root, ".afm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".afm", "secrets.env"), []byte("API_TOKEN=s3cr3t-value-1234\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendTask(t, runDir, "t-helper", "Review with s3cr3t-value-1234", 5)
	t.Setenv("HOME", t.TempDir())

	for name, opts := range map[string]LoadOptions{"with AfmRoot": {AfmRoot: root}, "without": {}} {
		src, err := Load(runDir, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		helper := slices.IndexFunc(src.Meta.Agents, func(a accounting.AgentMeta) bool { return a.ID == "helper:t-helper" })
		if helper < 0 {
			t.Fatalf("%s: meta agents %+v lack the helper", name, src.Meta.Agents)
		}
		masked := !strings.Contains(src.Meta.Agents[helper].Title, "s3cr3t-value-1234")
		if masked != (name == "with AfmRoot") {
			t.Errorf("%s: helper title %q, masked = %v", name, src.Meta.Agents[helper].Title, masked)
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
