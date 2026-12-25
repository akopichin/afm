package main

import (
	"reflect"
	"testing"

	implgraph "github.com/akopichin/afm-engine/testkit/orchestrator/graph"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/server"
)

// TestRestart_DashboardConfigBuiltAfterRegistry: the dashboard's static stage config (dashboardStageConfig,
// run.go's real production call feeding registryStageProvider) must be built from the SAME registry-resolved
// stage slice RestoreOrPersist returns — not from a flow.yaml re-parse — so a stage's dashboard-facing shape
// (here: its predefined Buttons) also survives an edited flow.yaml across a restart.
func TestRestart_DashboardConfigBuiltAfterRegistry(t *testing.T) {
	dir := t.TempDir()
	original := []flow.Stage{{ID: "build", Buttons: flow.Buttons{{Label: "Run linter", Prompt: "lint it"}}}}
	if _, err := implgraph.RestoreOrPersist(dir, original); err != nil {
		t.Fatalf("first run: %v", err)
	}

	edited := []flow.Stage{{ID: "build"}} // flow.yaml edited: button removed — must NOT reach the dashboard
	stages, err := implgraph.RestoreOrPersist(dir, edited)
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}

	cfg := dashboardStageConfig(stages, profileTitles(nil))
	buildCfg, ok := cfg["build"]
	if !ok {
		t.Fatal(`dashboardStageConfig(stages, profileTitles(nil))["build"] missing`)
	}
	if len(buildCfg.Buttons) != 1 || buildCfg.Buttons[0] != "Run linter" {
		t.Fatalf("dashboard config built from the edited stages, not the registry-restored ones: %+v", buildCfg)
	}
}

func TestDashboardStageConfigCarriesDeclaredArtifacts(t *testing.T) {
	cfg := dashboardStageConfig([]flow.Stage{{ID: "a", Artifacts: []flow.Artifact{{Name: "report", Path: "./r.md"}}}}, profileTitles(nil))
	want := []server.DeclaredArtifact{{Name: "report", Path: "./r.md"}}
	if !reflect.DeepEqual(cfg["a"].Artifacts, want) {
		t.Fatalf("Artifacts = %+v, want %+v", cfg["a"].Artifacts, want)
	}
}

func TestDashboardStageConfigPreCompletionBudget(t *testing.T) {
	zero, three := 0, 3
	cfg := dashboardStageConfig([]flow.Stage{
		{ID: "default"},
		{ID: "zero", PreCompletion: &flow.PreCompletionSpec{MaxFailures: &zero}},
		{ID: "three", PreCompletion: &flow.PreCompletionSpec{MaxFailures: &three}},
	}, profileTitles(nil))
	got := map[string]int{}
	for id, c := range cfg {
		got[id] = c.PreCompletionMaxFailures
	}
	want := map[string]int{"default": 1, "zero": 0, "three": 3}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("budgets = %v, want %v", got, want)
	}
}

func TestDashboardStageConfigNamesInsertionPoints(t *testing.T) {
	cfg := dashboardStageConfig([]flow.Stage{{ID: "plan"}, {ID: "tasks", StagesFrom: "plan/stages.json"}}, profileTitles(nil))
	if cfg["tasks"].StagesFrom != "plan/stages.json" || cfg["plan"].StagesFrom != "" {
		t.Fatalf("configs = %+v, want only tasks as an insertion point", cfg)
	}
}
