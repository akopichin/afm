package runreport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/usageview"
)

// pointRun is a finished stage and an insertion point after it that ended in the given status.
func pointRun(t *testing.T, end state.StageStatus) *Sources {
	t.Helper()
	_, runDir, _ := newAfmRoot(t, reportRunID, "plan", "tasks")
	registry, err := json.Marshal([]flow.Stage{{ID: "plan"}, {ID: "tasks", StagesFrom: "plan/stages.json", DependsOn: []string{"plan"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "graph_registry.json"), registry, 0o600); err != nil {
		t.Fatal(err)
	}
	if end != state.StatusDone {
		last, err := json.Marshal(state.Transition{Seq: 5, Time: fixtureStart.Add(5 * time.Second), StageID: "tasks", From: state.StatusDone, To: end, Event: "test"})
		if err != nil {
			t.Fatal(err)
		}
		appendRaw(t, filepath.Join(runDir, "events.jsonl"), string(last)+"\n")
	}
	src, err := Load(runDir, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func reportedStages(r *Report) (stages, catalog []string) {
	for _, s := range r.Stages {
		stages = append(stages, s.ID)
	}
	for _, s := range r.Analytics.Catalog.Stages {
		catalog = append(catalog, s.ID)
	}
	return stages, catalog
}

// A reader counts the stages and the time of the report as work; a point is neither.
func TestBuildLeavesOutAHiddenInsertionPoint(t *testing.T) {
	src := pointRun(t, state.StatusDone)
	src.State.Stages["plan"] = stageWithTiming(100, 0, 0, 0, 0, 0)
	src.State.Stages["tasks"] = stageWithTiming(7, 0, 0, 0, 0, 0)
	r := mustBuild(t, src, Options{Mode: usageview.ModeNoMoney})
	stages, catalog := reportedStages(r)
	if want := []string{"plan"}; !slices.Equal(stages, want) || !slices.Equal(catalog, want) {
		t.Errorf("stages = %v, catalog = %v, want only plan", stages, catalog)
	}
	if r.StageTime.WorkingMS != 100 {
		t.Errorf("working time = %d, want the 100 of plan", r.StageTime.WorkingMS)
	}
}

func TestBuildShowsAFailedInsertionPoint(t *testing.T) {
	r := mustBuild(t, pointRun(t, state.StatusFailed), Options{Mode: usageview.ModeNoMoney})
	stages, catalog := reportedStages(r)
	if want := []string{"plan", "tasks"}; !slices.Equal(stages, want) || !slices.Equal(catalog, want) {
		t.Fatalf("stages = %v, catalog = %v, want plan and the point", stages, catalog)
	}
	if r.Stages[1].Status != string(state.StatusFailed) {
		t.Errorf("the point = %+v, want it failed", r.Stages[1])
	}
}

// A budget pause of the run gives the point a scope that stays in the journal after the point is done.
func TestBuildLeavesOutTheBudgetOfAHiddenInsertionPoint(t *testing.T) {
	const declared = `{"seq":9,"kind":"operation_committed","schema_version":1,"operation_id":"declare","actor":{},"target":{},` +
		`"payload":{"op_kind":"budget_declare","effects":[` +
		`{"kind":"budget_scope_declared","target":{},"payload":{"scope":"run","kind":"run","base":{"tokens":1000,"stop_policy":"hard"},"base_source":"declaration","declaration":{"kind":"flow"}}},` +
		`{"kind":"budget_scope_declared","target":{},"payload":{"scope":"stage:plan","kind":"stage","parent":"run","base_source":"none"}},` +
		`{"kind":"budget_scope_declared","target":{},"payload":{"scope":"stage:tasks","kind":"stage","parent":"run","base_source":"none"}}]}}`
	for end, want := range map[state.StageStatus][]string{
		state.StatusDone:   {"run", "stage:plan"},
		state.StatusPaused: {"run", "stage:plan", "stage:tasks"},
	} {
		runDir := pointRun(t, end).RunDir
		appendRaw(t, filepath.Join(runDir, "events.jsonl"), declared+"\n")
		src, err := Load(runDir, LoadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var scopes []string
		for _, item := range mustBuild(t, src, Options{Mode: usageview.ModeNoMoney}).Budgets.Items {
			scopes = append(scopes, item.Scope)
		}
		if !slices.Equal(scopes, want) {
			t.Errorf("budgets with a point in %s = %v, want %v", end, scopes, want)
		}
	}
}

// A person who names the point asks for it.
func TestBuildOfAHiddenInsertionPointAskedByName(t *testing.T) {
	r := mustBuild(t, pointRun(t, state.StatusDone), Options{Mode: usageview.ModeNoMoney, StageID: "tasks"})
	if stages, _ := reportedStages(r); !slices.Equal(stages, []string{"tasks"}) {
		t.Fatalf("stages = %v, want the point", stages)
	}
}
