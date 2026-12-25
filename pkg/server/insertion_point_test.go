package server

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/agentcomm"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/graph"
	"github.com/akopichin/afm/contracts/state"
)

const testStagesFrom = "plan/stages.json"

// insertionServer serves the one stage of newTestServer as an insertion point.
func insertionServer(t *testing.T, cfg Config) (*Server, *implstate.Store) {
	t.Helper()
	cfg.Stages = StaticStageConfigs{testStageID: {Name: "Tasks", StagesFrom: testStagesFrom}}
	srv := newTestServer(t, cfg)
	return srv, srv.store.(*implstate.Store)
}

func move(t *testing.T, store *implstate.Store, from, to state.StageStatus, event, reason string) {
	t.Helper()
	if err := store.Apply(&state.Transition{StageID: testStageID, From: from, To: to, Event: event, Reason: reason}); err != nil {
		t.Fatal(err)
	}
}

func onlyStage(t *testing.T, srv *Server) StageView {
	t.Helper()
	stages := decodeStatus(t, srv).Stages
	if len(stages) != 1 {
		t.Fatalf("stages = %+v, want one", stages)
	}
	return stages[0]
}

// A client tells a point by stages_from and leaves it out while it is hidden; the point itself stays in the answer.
func TestStatusHidesAnInsertionPointUnlessItStands(t *testing.T) {
	srv, store := insertionServer(t, Config{})
	if point := onlyStage(t, srv); point.StagesFrom != testStagesFrom || !point.Hidden || point.Name != "Tasks" {
		t.Fatalf("a waiting point = %+v, want it hidden with stages_from", point)
	}
	move(t, store, state.StatusPending, state.StatusPaused, "test_pause", "")
	if point := onlyStage(t, srv); point.Hidden {
		t.Fatalf("a paused point is hidden: %+v", point)
	}
}

// Its panel is for Retry and Continue: a point writes no plan to read.
func TestBuildStageViewsShowsThePlanPanelOnlyOfAStandingPoint(t *testing.T) {
	for status, want := range map[state.StageStatus]bool{
		state.StatusRunning: false, state.StatusDone: false, state.StatusFailed: true, state.StatusPaused: true,
	} {
		rs := state.RunState{StageOrder: []string{"tasks"}, Stages: map[string]state.StageState{"tasks": {Status: status}}}
		views := BuildStageViews(rs, t.TempDir(), map[string]StageConfig{"tasks": {StagesFrom: testStagesFrom}}, nil)
		if views[0].ShowPlan != want {
			t.Errorf("a point in %s: show_plan = %v, want %v", status, views[0].ShowPlan, want)
		}
	}
}

// The reason of a failed point is in no feed: the answer carries it, for the last failure only and without secrets.
func TestStatusSaysWhyAnInsertionPointFailed(t *testing.T) {
	srv, store := insertionServer(t, Config{RedactSecrets: func(text string) string {
		return strings.ReplaceAll(text, "hunter2", "***")
	}})
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "the first mistake")
	move(t, store, state.StatusFailed, state.StatusPending, "retry", "")
	if point := onlyStage(t, srv); point.FailureReason != "" {
		t.Fatalf("a point that runs again keeps the reason %q", point.FailureReason)
	}
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "stage plan:\nunknown template hunter2")

	point := onlyStage(t, srv)
	if point.Hidden {
		t.Fatal("a failed point is hidden")
	}
	if want := "stage plan:\nunknown template ***"; point.FailureReason != want {
		t.Fatalf("failure_reason = %q, want %q", point.FailureReason, want)
	}
}

// earlierSnapshot is the store of a request whose snapshot was taken before the journal went on.
type earlierSnapshot struct {
	RunStateReader
	taken state.RunState
}

func (s earlierSnapshot) Snapshot() state.RunState { return s.taken }

// The reason belongs to the failure the answer shows, not to the one of the next attempt.
func TestStatusGivesTheReasonOfTheFailureItShows(t *testing.T) {
	srv, store := insertionServer(t, Config{})
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "the first mistake")
	srv.store = earlierSnapshot{RunStateReader: store, taken: store.Snapshot()}
	move(t, store, state.StatusFailed, state.StatusPending, "retry", "")
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "the second mistake")

	if got := onlyStage(t, srv).FailureReason; got != "the first mistake" {
		t.Fatalf("failure_reason = %q, want the one of the snapshot", got)
	}
}

func TestStatusOfAnOrdinaryStageHasNoInsertionFields(t *testing.T) {
	srv := newTestServer(t, Config{Stages: StaticStageConfigs{testStageID: {}}})
	move(t, srv.store.(*implstate.Store), state.StatusPending, state.StatusFailed, "fail", "it broke")
	w := budgetRequest(srv, http.MethodGet, "/api/status", "")
	for _, key := range []string{"stages_from", "hidden", "failure_reason"} {
		if strings.Contains(w.Body.String(), `"`+key+`"`) {
			t.Errorf("the status of a flow without insertion points has %q: %s", key, w.Body)
		}
	}
}

// The added stages stand where the point stands, before the stages that wait for them.
func TestBuildStageViewsPutsAddedStagesAtTheirPoint(t *testing.T) {
	pending := state.StageState{Status: state.StatusPending}
	rs := state.RunState{
		StageOrder: []string{"plan", "tasks", "first", "second", "side", "check"},
		Stages: map[string]state.StageState{
			"plan": {Status: state.StatusDone}, "tasks": {Status: state.StatusDone},
			"first": pending, "second": pending, "side": pending, "check": pending,
		},
	}
	views := BuildStageViews(rs, t.TempDir(), map[string]StageConfig{
		"plan":   {},
		"tasks":  {StagesFrom: testStagesFrom, DependsOn: []string{"plan"}},
		"first":  {DependsOn: []string{"plan"}},
		"second": {DependsOn: []string{"first"}},
		"side":   {DependsOn: []string{"plan"}},
		"check":  {DependsOn: []string{"tasks", "second"}},
	}, nil)

	var visible []string
	for _, v := range views {
		if !v.Hidden {
			visible = append(visible, v.ID)
		}
	}
	if want := []string{"plan", "first", "second", "side", "check"}; !slices.Equal(visible, want) {
		t.Fatalf("visible stages = %v, want %v", visible, want)
	}
}

// A hidden point is not offered as a filter of the usage.
func TestUsageCatalogLeavesOutAHiddenInsertionPoint(t *testing.T) {
	src := newUsageSource()
	src.edit(func(in *accounting.AnalyticsInput) {
		in.Meta.Stages = append(in.Meta.Stages, accounting.StageMeta{ID: testStageID, Title: testStageID})
	})
	srv, store := insertionServer(t, Config{UsageAnalytics: src, UsageMode: UsageModeFull})

	stageIDs := func() []string {
		var ids []string
		for _, s := range decodeUsage(t, getUsage(t, srv, "")).Catalog.Stages {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got, want := stageIDs(), []string{"build", "review"}; !slices.Equal(got, want) {
		t.Fatalf("catalog = %v, want %v", got, want)
	}
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "wrong file")
	if got, want := stageIDs(), []string{"build", "review", testStageID}; !slices.Equal(got, want) {
		t.Fatalf("catalog with a failed point = %v, want %v", got, want)
	}
}

// The engine lists a scope for every stage; the scope of a hidden point spends nothing and has no row.
func TestBudgetListLeavesOutAHiddenInsertionPoint(t *testing.T) {
	scope := budget.StageScope(testStageID)
	srv, store := insertionServer(t, Config{Budgets: &fakeBudgets{view: budget.View{Scope: scope, Kind: budget.ViewStage}}})

	list := func() []budget.View {
		w := budgetRequest(srv, http.MethodGet, "/api/budgets", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return decodeBody[struct {
			Budgets []budget.View `json:"budgets"`
		}](t, w).Budgets
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("budgets = %+v, want none", got)
	}
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "wrong file")
	if got := list(); len(got) != 1 || got[0].Scope != scope {
		t.Fatalf("budgets with a failed point = %+v, want its scope", got)
	}
}

// The list of colleagues names a point only while the point is on the screen.
func TestMeshParticipantsLeaveOutAHiddenInsertionPoint(t *testing.T) {
	fake := newFakeMeshActions()
	fake.participants = []agentcomm.Participant{
		{ID: "user", Kind: agentcomm.KindUser, Scope: agentcomm.ScopeRun, Reachable: true},
		{ID: "stage:" + testStageID, Kind: agentcomm.KindStageAgent, Scope: agentcomm.ScopeStage, StageID: testStageID},
	}
	srv, store := insertionServer(t, Config{Mesh: fake})

	ids := func() []any {
		w, resp := doMeshJSON(t, srv, http.MethodGet, "/api/mesh/participants", nil, false)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		var ids []any
		for _, p := range resp["participants"].([]any) {
			ids = append(ids, p.(map[string]any)["id"])
		}
		return ids
	}
	if got, want := ids(), []any{"user"}; !slices.Equal(got, want) {
		t.Fatalf("participants = %v, want %v", got, want)
	}
	move(t, store, state.StatusPending, state.StatusFailed, "fail", "wrong file")
	if got, want := ids(), []any{"user", "stage:" + testStageID}; !slices.Equal(got, want) {
		t.Fatalf("participants with a failed point = %v, want %v", got, want)
	}
}

// The dialog shows a hidden point as the stages it still has to add; once they are added, they are dependencies too.
func TestGraphPreviewSaysWhatAHiddenInsertionPointStandsFor(t *testing.T) {
	for status, want := range map[state.StageStatus]map[string]string{
		state.StatusPending: {testStageID: testStagesFrom},
		state.StatusDone:    {testStageID: ""},
		state.StatusFailed:  nil,
	} {
		t.Run(string(status), func(t *testing.T) {
			dependsOn := []string{"other", testStageID}
			fake := &fakeGraphActions{preview: control.AddStagePreview{Plan: graph.InsertionPlan{Stage: flow.Stage{ID: "new", DependsOn: dependsOn}}}}
			srv, store := insertionServer(t, Config{GraphActions: fake})
			if status != state.StatusPending {
				move(t, store, state.StatusPending, status, "test", "")
			}

			w := postGraph(t, srv, "/api/run/graph/preview", addStageBody("append", "new", "claude", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			stage := decodeBody[struct {
				Stage stagePreviewView `json:"stage"`
			}](t, w).Stage
			if !maps.Equal(stage.PlannedIn, want) {
				t.Errorf("planned_in = %v, want %v", stage.PlannedIn, want)
			}
			if !slices.Equal(stage.DependsOn, dependsOn) {
				t.Errorf("depends_on = %v, want the real dependencies %v", stage.DependsOn, dependsOn)
			}
		})
	}
}
