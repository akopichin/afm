package mcpserver

import (
	"context"
	"slices"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
)

var (
	updateAndResume = []budget.Action{budget.ActionUpdate, budget.ActionResume}
	updateOnly      = []budget.Action{budget.ActionUpdate}
	runLimitHold    = &budget.Hold{Reason: budget.HoldLimitReached, Scope: budget.RunScope()}
	heldByRun       = &budget.Hold{Reason: budget.HoldParentLimitReached, Scope: budget.RunScope()}
)

// runLimitViews are the engine's views of one run limit reached in a flow of three stages: the running stage
// got its own hold caused by the run, the others only inherit it.
func runLimitViews() []budget.View {
	return []budget.View{
		{Scope: budget.RunScope(), Revision: 3, Hold: runLimitHold, Actions: updateAndResume},
		{Scope: budget.StageScope("a"), Revision: 1, Hold: heldByRun, Actions: updateAndResume},
		{Scope: budget.StageScope("b"), Revision: 1, Hold: heldByRun, Actions: updateOnly},
		{Scope: budget.StageScope("c"), Revision: 1, Hold: heldByRun, Actions: updateOnly},
	}
}

func TestStatusBudgetHoldIsOneActionOnTheScopeThatCausedIt(t *testing.T) {
	h := newHarness(t, "budget")
	h.budgets.views = runLimitViews()

	got := actionsOf(t, h.status(), actionBudgetHold)

	if len(got) != 1 {
		t.Fatalf("budget actions = %+v, want one for the run", got)
	}
	if got[0].Scope != "run" || got[0].StageID != "" || got[0].Revision != "3" || got[0].Reason != string(budget.HoldLimitReached) {
		t.Errorf("budget action = %+v", got[0])
	}
	if !slices.Equal(got[0].AllowedActions, []string{toolActionBudgetSet, toolActionBudgetCont}) {
		t.Errorf("allowed = %v", got[0].AllowedActions)
	}
}

func TestStatusBudgetHoldOffersOnlyTheActionsOfTheView(t *testing.T) {
	h := newHarness(t, "budget")
	h.budgets.views = []budget.View{
		{Scope: budget.RunScope(), Revision: 1, Actions: updateOnly},
		{Scope: budget.StageScope("a"), Revision: 2, Actions: updateOnly,
			Hold: &budget.Hold{Reason: budget.HoldRatesMissing, Scope: budget.StageScope("a")}},
	}

	got := actionsOf(t, h.status(), actionBudgetHold)

	if len(got) != 1 || got[0].Scope != "stage:a" || got[0].StageID != "a" || got[0].Revision != "2" {
		t.Fatalf("budget actions = %+v", got)
	}
	if !slices.Equal(got[0].AllowedActions, []string{toolActionBudgetSet}) {
		t.Errorf("allowed = %v, want only budget_adjust", got[0].AllowedActions)
	}
}

func TestStatusBudgetHeldStageIsNotOfferedContinue(t *testing.T) {
	h := newHarness(t, "stages,budget")
	h.run.setStage("a", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusRunning})
	h.run.setStage("m", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusRunning})
	h.budgets.views = []budget.View{
		{Scope: budget.RunScope(), Revision: 1, Actions: updateOnly},
		{Scope: budget.StageScope("a"), Revision: 1, Actions: updateAndResume,
			Hold: &budget.Hold{Reason: budget.HoldLimitReached, Scope: budget.StageScope("a")}},
		{Scope: budget.StageScope("m"), Revision: 1, Actions: updateOnly},
	}

	paused := map[string]pendingAction{}
	for _, a := range actionsOf(t, h.status(), actionPaused) {
		paused[a.StageID] = a
	}

	held := paused["a"]
	if slices.Contains(held.AllowedActions, toolActionContinue) {
		t.Errorf("continue offered for a stage the budget holds: %+v", held)
	}
	if held.Reason != string(budget.HoldLimitReached) || held.Scope != "stage:a" {
		t.Errorf("held stage = %+v, want the hold as the reason and its scope", held)
	}
	manual := paused["m"]
	if !slices.Equal(manual.AllowedActions, []string{toolActionContinue}) || manual.Reason != string(state.StatusRunning) {
		t.Errorf("manually paused stage = %+v", manual)
	}
}

func TestStatusQuestionOfAPausedStageStaysAnswerable(t *testing.T) {
	h := newHarness(t, "reply,stages,budget")
	h.run.setStage("a", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusAwaitingUserInput})
	h.ask("a", "q1", "which one?")
	h.budgets.views = runLimitViews()

	res := h.status()

	qs := actionsOf(t, res, actionQuestion)
	if len(qs) != 1 || qs[0].StageID != "a" || qs[0].QuestionID != "q1" || qs[0].Question != "which one?" {
		t.Fatalf("question actions = %+v", qs)
	}
	if qs[0].ID != "a:question:planning:q1" || !slices.Equal(qs[0].AllowedActions, []string{toolActionReply}) {
		t.Errorf("question action = %+v", qs[0])
	}
	paused := actionsOf(t, res, actionPaused)
	if len(paused) != 1 || slices.Contains(paused[0].AllowedActions, toolActionContinue) || paused[0].Scope != "run" {
		t.Errorf("paused actions = %+v", paused)
	}
}

// closedEngine is the engine's answer once a draining run stopped admitting commands.
var closedEngine = &engine.Error{Kind: engine.KindClosed, Message: "run is shutting down"}

func TestStatusReportsTheClosingRunInsteadOfDroppingAttention(t *testing.T) {
	for name, closeEngine := range map[string]func(*harness){
		"budgets":  func(h *harness) { h.budgets.failList(closedEngine) },
		"approval": func(h *harness) { h.approval.snapErr = closedEngine },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "approve,stages,budget")
			h.run.setStatus("plan", state.StatusAwaitingApproval)
			h.writeFile("plan/plan.md", "# p")
			h.approval.snaps["plan"] = control.ApprovalSnapshot{Revision: "rev-1", PlanMarkdown: "# p"}
			h.budgets.views = runLimitViews()
			closeEngine(h)

			res, err := h.connect(t, nil).CallTool(context.Background(), &sdkmcp.CallToolParams{Name: toolRunStatus})
			if err != nil {
				t.Fatal(err)
			}
			if code := errCode(t, res); code != codeClosed {
				t.Fatalf("code = %q, want %q", code, codeClosed)
			}
		})
	}
}

func TestWaitDoesNotWakeWithAttentionGoneWhenTheRunCloses(t *testing.T) {
	h := newHarness(t, "budget")
	h.run.setStatus("a", state.StatusRunning)
	h.budgets.views = runLimitViews()
	out := h.startWait(context.Background(), h.cursor(), 30)
	h.parked()

	h.budgets.failList(closedEngine)
	h.bus.impulse()
	h.clk.BlockUntil(3) // the coalescing timer
	h.clk.Advance(coalesceDelay)
	h.clk.Advance(defaultWaitSeconds * time.Second)

	got := recv(t, out)
	if got.err == nil {
		t.Fatalf("wait returned a status while the run closes: %+v", got.res.PendingActions)
	}
	if code := toolError(got.err).Code; code != codeClosed {
		t.Fatalf("code = %q, want %q", code, codeClosed)
	}
}
