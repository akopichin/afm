package mcpserver

import (
	"slices"
	"testing"

	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/server"
)

// A client counts and waits for work, so a point that only adds stages is in no list, count or cursor.
func TestStatusLeavesOutAHiddenInsertionPoint(t *testing.T) {
	h := newHarness(t, "stages", withInsertionPoint)
	h.run.setStatus("plan", state.StatusRunning)
	h.run.setStatus("tasks", state.StatusPending)
	before := h.status().Cursor
	h.run.setStatus("tasks", state.StatusRunning)

	res := h.status()
	if ids := summaryIDs(res); !slices.Equal(ids, []string{"plan"}) {
		t.Errorf("stages = %v, want only plan", ids)
	}
	if len(res.Counts) != 1 || res.Counts["running"] != 1 {
		t.Errorf("counts = %v, want one running stage", res.Counts)
	}
	if !slices.Equal(res.ActiveStages, []string{"plan"}) {
		t.Errorf("active stages = %v, want only plan", res.ActiveStages)
	}
	if res.Cursor != before {
		t.Error("a hidden point woke the waiting client")
	}
}

// The stages of a plan stay together, whatever other branch waits for the same stage.
func TestStatusListsAddedStagesAtTheirPoint(t *testing.T) {
	order := []string{"plan", "tasks", "first", "second", "side"}
	h := newHarness(t, "stages", func(c *Config) {
		c.Stages = server.StaticStageConfigs{
			"plan":   {},
			"tasks":  {StagesFrom: "plan/stages.json", DependsOn: []string{"plan"}},
			"first":  {DependsOn: []string{"plan"}},
			"second": {DependsOn: []string{"first"}},
			"side":   {DependsOn: []string{"plan"}},
		}
	})
	for _, id := range order {
		h.run.setStatus(id, state.StatusDone)
	}
	if got, want := summaryIDs(h.status()), []string{"plan", "first", "second", "side"}; !slices.Equal(got, want) {
		t.Errorf("stages = %v, want %v", got, want)
	}
}

func TestStatusReportsAFailedInsertionPoint(t *testing.T) {
	h := newHarness(t, "stages", withInsertionPoint)
	h.run.setStatus("plan", state.StatusDone)
	h.run.setStatus("tasks", state.StatusFailed)

	res := h.status()
	if ids := summaryIDs(res); !slices.Equal(ids, []string{"plan", "tasks"}) || res.Stages[1].StagesFrom != "plan/stages.json" {
		t.Errorf("stages = %+v, want plan and the failed point", res.Stages)
	}
	if res.Counts["failed"] != 1 {
		t.Errorf("counts = %v, want the failed point", res.Counts)
	}
	failed := actionsOf(t, res, actionFailed)
	if len(failed) != 1 || failed[0].StageID != "tasks" || !slices.Equal(failed[0].AllowedActions, []string{toolActionRetry}) {
		t.Errorf("pending actions = %+v, want a retry of the point", res.PendingActions)
	}
}

func withInsertionPoint(c *Config) {
	c.Stages = server.StaticStageConfigs{
		"plan":  {},
		"tasks": {StagesFrom: "plan/stages.json", DependsOn: []string{"plan"}},
	}
}

func summaryIDs(res statusResult) []string {
	ids := make([]string, len(res.Stages))
	for i, s := range res.Stages {
		ids[i] = s.ID
	}
	return ids
}
