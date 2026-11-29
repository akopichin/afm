package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm-engine/engine"
	implstagefiles "github.com/akopichin/afm-engine/testkit/orchestrator/stagefiles"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/control"
	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/server"
)

func actionsOf(t *testing.T, res statusResult, typ string) []pendingAction {
	t.Helper()
	var out []pendingAction
	for _, a := range res.PendingActions {
		if a.Type == typ {
			out = append(out, a)
		}
	}
	return out
}

func TestStatusQuestionsInTwoStagesGiveTwoActions(t *testing.T) {
	h := newHarness(t, "reply")
	h.run.setStatus("a", state.StatusAwaitingUserInput)
	h.run.setStatus("b", state.StatusAwaitingUserInput)
	h.run.setStatus("c", state.StatusRunning)
	h.ask("a", "q1", "first?")
	h.ask("b", "q1", "second?")

	res := h.svc.buildStatus(context.Background())

	qs := actionsOf(t, res, actionQuestion)
	if len(qs) != 2 || !res.AttentionRequired {
		t.Fatalf("want two question actions, got %+v", res.PendingActions)
	}
	if qs[0].StageID != "a" || qs[0].Question != "first?" || qs[0].QuestionID != "q1" || qs[0].Phase != "planning" {
		t.Fatalf("unexpected first action %+v", qs[0])
	}
	if !slices.Equal(qs[0].AllowedActions, []string{toolActionReply}) {
		t.Fatalf("reply must be allowed with group reply, got %v", qs[0].AllowedActions)
	}
	if !slices.Equal(res.ActiveStages, []string{"c"}) || res.Counts["awaiting_user_input"] != 2 {
		t.Fatalf("counts/active wrong: %+v %v", res.Counts, res.ActiveStages)
	}
}

func TestStatusReadOnlyOffersNoActions(t *testing.T) {
	h := newHarness(t, "")
	h.run.setStatus("a", state.StatusFailed)
	res := h.svc.buildStatus(context.Background())
	if got := actionsOf(t, res, actionFailed); len(got) != 1 || len(got[0].AllowedActions) != 0 {
		t.Fatalf("read-only must list the failure with no actions: %+v", res.PendingActions)
	}
	if len(res.Permissions) != 0 {
		t.Fatalf("permissions = %v", res.Permissions)
	}
}

func TestStatusApprovalCarriesSnapshotRevision(t *testing.T) {
	h := newHarness(t, "approve,stages")
	h.run.setStatus("plan", state.StatusAwaitingApproval)
	h.writeFile("plan/plan.md", "# p")
	h.approval.snaps["plan"] = control.ApprovalSnapshot{RunID: "run-1", StageID: "plan", Revision: "rev-7", PlanMarkdown: "# p"}

	res := h.svc.buildStatus(context.Background())

	got := actionsOf(t, res, actionApproval)
	if len(got) != 1 || got[0].Revision != "rev-7" {
		t.Fatalf("approval action = %+v", got)
	}
	if !slices.Contains(got[0].AllowedActions, toolActionApprove) || !slices.Contains(got[0].AllowedActions, toolActionRevise) {
		t.Fatalf("allowed = %v", got[0].AllowedActions)
	}
	if want := planURI("run-1", "plan", "rev-7"); !slices.Contains(got[0].Resources, want) {
		t.Fatalf("plan resource %q missing in %v", want, got[0].Resources)
	}
}

func TestStatusApprovalUnavailableOffersNoApprove(t *testing.T) {
	for name, tune := range map[string]func(*harness){
		"snapshot error": func(h *harness) {
			h.approval.snapErr = &engine.Error{Kind: engine.KindConflict, Code: control.CodeApprovalUnavailable, Message: "legacy state"}
		},
		"no approval support": nil,
	} {
		t.Run(name, func(t *testing.T) {
			var cfg []func(*Config)
			if tune == nil {
				cfg = append(cfg, func(c *Config) { c.Approval = nil })
			}
			h := newHarness(t, "approve,stages", cfg...)
			if tune != nil {
				tune(h)
			}
			h.writeFile("plan/plan.md", "# p")
			h.run.setStatus("plan", state.StatusAwaitingApproval)

			got := actionsOf(t, h.svc.buildStatus(context.Background()), actionApproval)

			if len(got) != 1 || got[0].Reason != control.CodeApprovalUnavailable || got[0].Revision != "" {
				t.Fatalf("approval action = %+v", got)
			}
			if slices.Contains(got[0].AllowedActions, toolActionApprove) {
				t.Fatalf("approve must not be offered without a snapshot: %v", got[0].AllowedActions)
			}
		})
	}
}

func TestStatusDistinguishesCauses(t *testing.T) {
	h := newHarness(t, "stages,budget")
	h.run.setStatus("f", state.StatusFailed)
	h.run.setStatus("hf", state.StatusHookFailed)
	h.run.setStage("p", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusRunning})
	h.run.setStage("q", state.StageState{Status: state.StatusAwaitingQuota, Quota: &state.QuotaWait{PauseReason: "no_reset"}})
	h.run.setStatus("ok", state.StatusDone)
	h.budgets.views = []budget.View{
		{Scope: budget.RunScope(), Revision: 3, Hold: &budget.Hold{Reason: budget.HoldLimitReached}},
		{Scope: budget.StageScope("f"), Revision: 1},
	}

	res := h.svc.buildStatus(context.Background())

	byType := map[string]pendingAction{}
	for _, a := range res.PendingActions {
		byType[a.Type] = a
	}
	for _, typ := range []string{actionFailed, actionHookFailed, actionPaused, actionQuota, actionBudgetHold} {
		if _, ok := byType[typ]; !ok {
			t.Errorf("missing %s in %+v", typ, res.PendingActions)
		}
	}
	if len(res.PendingActions) != 5 {
		t.Errorf("want five distinct actions, got %+v", res.PendingActions)
	}
	if byType[actionPaused].Reason != "running" || byType[actionQuota].Reason != "no_reset" {
		t.Errorf("reasons: paused=%q quota=%q", byType[actionPaused].Reason, byType[actionQuota].Reason)
	}
	hold := byType[actionBudgetHold]
	if hold.Scope != "run" || hold.Revision != "3" || !slices.Equal(hold.AllowedActions, []string{toolActionBudgetSet, toolActionBudgetCont}) {
		t.Errorf("budget hold = %+v", hold)
	}
	if len(byType[actionHookFailed].AllowedActions) != 0 {
		t.Errorf("hook_failed has no MCP action: %v", byType[actionHookFailed].AllowedActions)
	}
}

func TestStatusCursorChangesOnlyWithModel(t *testing.T) {
	h := newHarness(t, "reply")
	h.run.setStatus("a", state.StatusRunning)
	first := h.svc.buildStatus(context.Background()).Cursor
	if again := h.svc.buildStatus(context.Background()).Cursor; again != first {
		t.Fatalf("cursor moved without a change: %s -> %s", first, again)
	}
	h.run.setStatus("a", state.StatusFailed)
	if next := h.svc.buildStatus(context.Background()).Cursor; next == first {
		t.Fatal("cursor did not move after a stage failed")
	}
	if !h.svc.cursorBelongs(first) || h.svc.cursorBelongs("v1:other:0123456789abcdef") || h.svc.cursorBelongs("junk") {
		t.Fatal("cursorBelongs misjudges run ownership")
	}
}

func TestStatusCostMoneyAndUnknown(t *testing.T) {
	run := &accounting.CostView{
		Coverage: "partial", TotalTokens: 1500, UncachedInput: 1000, Output: 500, Metered: 2, PricedInvocations: 2, EstimatedCostUSD: 1.25,
	}
	unmetered := &accounting.CostView{Coverage: "none", Unmetered: 1}
	issues := []accounting.CoverageIssue{{Kind: "unmetered"}, {Kind: "unpriced"}}
	cases := []struct {
		name      string
		showMoney bool
		bundle    *accounting.CostBundle
		wantUSD   string // "absent", "null" or a number
		wantToken bool
		want      costSummary
	}{
		{"money hidden", false, &accounting.CostBundle{Run: run, HasData: true, Health: accounting.HealthOK, Issues: issues}, "absent", true,
			costSummary{Health: "ok", HasData: true, Coverage: "partial", Issues: 2}},
		{"money shown", true, &accounting.CostBundle{Run: run, HasData: true, Health: accounting.HealthOK}, "1.25", true,
			costSummary{Health: "ok", HasData: true, Coverage: "partial"}},
		{"unmetered usage is unknown tokens", true, &accounting.CostBundle{Run: unmetered, HasData: true, Health: accounting.HealthAbsent}, "null", false,
			costSummary{Health: string(accounting.HealthAbsent), HasData: true, Coverage: "none"}},
		{"no data hides nothing but money", false, &accounting.CostBundle{Health: accounting.HealthUnavailable}, "absent", false,
			costSummary{Health: string(accounting.HealthUnavailable)}},
		{"no data shown money is null", true, &accounting.CostBundle{Health: accounting.HealthUnavailable}, "null", false,
			costSummary{Health: string(accounting.HealthUnavailable)}},
		{"no provider", true, nil, "null", false, costSummary{Health: string(accounting.HealthUnavailable)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "", func(c *Config) {
				c.ShowMoney = tc.showMoney
				if tc.bundle != nil {
					c.Cost = fakeCost{*tc.bundle}
				}
			})
			got := h.svc.buildStatus(context.Background()).Cost
			if got.Health != tc.want.Health || got.HasData != tc.want.HasData || got.Coverage != tc.want.Coverage || got.Issues != tc.want.Issues {
				t.Fatalf("cost = %+v, want %+v", got, tc.want)
			}
			if (got.Tokens != nil) != tc.wantToken || (tc.wantToken && got.Tokens.Total != 1500) {
				t.Fatalf("tokens = %+v", got.Tokens)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			usd, present := fields["estimated_cost_usd"]
			switch {
			case tc.wantUSD == "absent" && present:
				t.Fatalf("money field present while hidden: %s", usd)
			case tc.wantUSD != "absent" && string(usd) != tc.wantUSD:
				t.Fatalf("estimated_cost_usd = %s, want %s", usd, tc.wantUSD)
			default:
			}
			if string(fields["tokens"]) == "null" == tc.wantToken {
				t.Fatalf("tokens field = %s", fields["tokens"])
			}
		})
	}
}

func TestStatusReportsRunStatus(t *testing.T) {
	h := newHarness(t, "")
	h.run.mu.Lock()
	h.run.rs.RunStatus = state.RunStatusInterrupted
	h.run.mu.Unlock()
	h.run.setStatus("a", state.StatusRunning)
	if got := h.svc.buildStatus(context.Background()).RunStatus; got != state.RunStatusInterrupted {
		t.Fatalf("run_status = %q, want %q", got, state.RunStatusInterrupted)
	}
	h.run.mu.Lock()
	h.run.rs.RunStatus = state.RunStatusFinished
	h.run.mu.Unlock()
	if got := h.svc.buildStatus(context.Background()).RunStatus; got != state.RunStatusFinished {
		t.Fatalf("run_status = %q, want %q", got, state.RunStatusFinished)
	}
}

func TestStatusToolOverMCP(t *testing.T) {
	h := newHarness(t, "reply")
	h.run.setStatus("a", state.StatusAwaitingUserInput)
	h.ask("a", "q1", "go?")
	session := h.connect(t, nil)

	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "afm_run_status"})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	var got statusResult
	decode(t, res, &got)
	if got.RunID != "run-1" || len(got.PendingActions) != 1 || got.Cursor == "" || !slices.Equal(got.Permissions, []Group{GroupReply}) {
		t.Fatalf("status = %+v", got)
	}
}

// TestStatusReportsPreCompletionRounds checks the raw JSON, because the keys are the contract: a blocked round
// carries the blocked flag and one pending action, a running review neither, a stage without a round no key.
func TestStatusReportsPreCompletionRounds(t *testing.T) {
	ds := &declaredStages{configs: map[string]server.StageConfig{
		"blocked":   {PreCompletionMaxFailures: 2},
		"reviewing": {PreCompletionMaxFailures: 1},
	}}
	h := newHarness(t, "", func(c *Config) { c.Stages = ds })
	round := func(id string, decision state.PreCompletionDecision) *state.PreCompletionRound {
		return &state.PreCompletionRound{
			ID: id, Phase: "execution", CorrectionCount: 1, Decision: decision,
			TaskIDs: []assistants.TaskID{"t-1"},
		}
	}
	h.run.setStage("blocked", state.StageState{
		Status: state.StatusAwaitingPreCompletion, PreCompletion: round("round-3", state.PreCompletionNeedsDecision),
	})
	h.run.setStage("reviewing", state.StageState{
		Status: state.StatusAwaitingPreCompletion, PreCompletion: round("round-5", state.PreCompletionReviewing),
	})
	h.run.setStatus("plain", state.StatusRunning)
	session := h.connect(t, nil)

	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "afm_run_status"})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Stages         []map[string]any `json:"stages"`
		PendingActions []map[string]any `json:"pending_actions"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	byID := map[string]map[string]any{}
	for _, st := range got.Stages {
		byID[st["id"].(string)] = st
	}

	blocked := byID["blocked"]
	wantRound := map[string]any{
		"round_id": "round-3", "phase": "execution", "decision": "needs_decision",
		"correction_count": float64(1), "max_failures": float64(2), "task_ids": []any{"t-1"},
	}
	if !reflect.DeepEqual(blocked["pre_completion"], wantRound) || blocked["pre_completion_blocked"] != any(true) {
		t.Fatalf("blocked stage = %v", blocked)
	}
	reviewing := byID["reviewing"]
	if round, _ := reviewing["pre_completion"].(map[string]any); round["decision"] != "reviewing" {
		t.Fatalf("reviewing stage = %v", reviewing)
	}
	if _, ok := reviewing["pre_completion_blocked"]; ok {
		t.Fatalf("a running review must not be blocked: %v", reviewing)
	}
	for _, key := range []string{"pre_completion", "pre_completion_blocked"} {
		if _, ok := byID["plain"][key]; ok {
			t.Fatalf("stage without a round has %q: %v", key, byID["plain"])
		}
	}

	if len(got.PendingActions) != 1 || got.PendingActions[0]["stage_id"] != "blocked" ||
		got.PendingActions[0]["type"] != "assistants_blocked" || got.PendingActions[0]["reason"] != "pre_completion" {
		t.Fatalf("pending_actions = %v", got.PendingActions)
	}
}

// Guards the shared stage facts: HTTP and MCP must agree on order, keys and absence of optional keys.
func TestStatusSharedFactsMatchHTTP(t *testing.T) {
	until := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	round := func(d state.PreCompletionDecision) *state.PreCompletionRound {
		return &state.PreCompletionRound{ID: "r", Phase: "execution", Decision: d}
	}
	ds := &declaredStages{configs: map[string]server.StageConfig{
		"late":    {Name: "Late", DependsOn: []string{"early"}},
		"early":   {},
		"blocked": {PreCompletionMaxFailures: 2},
	}}
	h := newHarness(t, "", func(c *Config) { c.Stages = ds })
	h.run.rs.StageNames = map[string]string{"early": "Recorded early"}
	h.run.setStage("late", state.StageState{Status: state.StatusPending})
	h.run.setStage("early", state.StageState{Status: state.StatusPaused, PausedFrom: state.StatusRunning})
	h.run.setStage("quota", state.StageState{
		Status: state.StatusAwaitingQuota, Quota: &state.QuotaWait{Provider: "claude", Source: "text", Until: until},
	})
	h.run.setStage("blocked", state.StageState{
		Status: state.StatusAwaitingPreCompletion, PreCompletion: round(state.PreCompletionNeedsDecision),
	})
	h.run.setStage("pausedround", state.StageState{
		Status: state.StatusPaused, PausedFrom: state.StatusAwaitingPreCompletion,
		PreCompletion: round(state.PreCompletionReviewing),
	})
	h.run.setStatus("verified", state.StatusRunning)
	implstagefiles.AppendNotice(h.dir, "verified", string(bus.EventVerifyStarted), map[string]any{"step": 1, "command": "codex"})

	rs := h.run.Snapshot()
	httpViews := server.BuildStageViews(rs, h.dir, ds.StageConfigs(), nil)
	mcpStages := h.svc.buildStatus(context.Background()).Stages

	if len(httpViews) != len(mcpStages) {
		t.Fatalf("stage count: http %d, mcp %d", len(httpViews), len(mcpStages))
	}
	shared := []string{"id", "name", "status", "paused_from", "quota", "pre_completion", "pre_completion_blocked"}
	for i, view := range httpViews {
		if view.ID != mcpStages[i].ID {
			t.Fatalf("order differs at %d: http %q, mcp %q", i, view.ID, mcpStages[i].ID)
		}
		httpKeys, mcpKeys := jsonKeys(t, view), jsonKeys(t, mcpStages[i])
		for _, key := range shared {
			if !reflect.DeepEqual(httpKeys[key], mcpKeys[key]) {
				t.Errorf("stage %s key %q: http %s, mcp %s", view.ID, key, httpKeys[key], mcpKeys[key])
			}
		}
		wantVerify := ""
		if view.Verify != nil {
			wantVerify = view.Verify.Phase
		}
		if mcpStages[i].Verify != wantVerify {
			t.Errorf("stage %s verify: http %q, mcp %q", view.ID, wantVerify, mcpStages[i].Verify)
		}
	}
}

// A stage that only the runtime registry knows is ordered by its depends_on, as the HTTP status orders it.
func TestStatusOrdersDynamicStageLikeHTTP(t *testing.T) {
	ds := &declaredStages{configs: map[string]server.StageConfig{
		"extra": {DependsOn: []string{"base"}},
		"first": {},
	}}
	h := newHarness(t, "", func(c *Config) { c.Stages = ds })
	h.run.setStatus("extra", state.StatusPending)
	h.run.setStatus("first", state.StatusDone)
	h.run.setStatus("base", state.StatusDone)

	got := h.svc.buildStatus(context.Background()).Stages
	httpViews := server.BuildStageViews(h.run.Snapshot(), h.dir, ds.StageConfigs(), nil)

	want := []string{"first", "base", "extra"}
	for i, id := range want {
		if got[i].ID != id || httpViews[i].ID != id {
			t.Fatalf("order differs at %d: mcp %q, http %q, want %q", i, got[i].ID, httpViews[i].ID, id)
		}
	}
}

// revisionStages returns a new configuration revision on every read, like a registry that changes between reads.
type revisionStages struct {
	mu    sync.Mutex
	reads int
}

func (r *revisionStages) StageConfigs() map[string]server.StageConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	return map[string]server.StageConfig{"build": {
		Name:      fmt.Sprintf("build v%d", r.reads),
		Artifacts: []server.DeclaredArtifact{{Name: fmt.Sprintf("report-v%d", r.reads), Path: fmt.Sprintf("./report-v%d.md", r.reads)}},
	}}
}

func (r *revisionStages) readCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

// One status response takes the stage name and its declared artifacts from a single configuration read.
func TestStatusStageListUsesOneConfigSnapshot(t *testing.T) {
	rev := &revisionStages{}
	h := newHarness(t, "", func(c *Config) { c.Stages = rev })
	h.run.setStatus("build", state.StatusDone)
	h.writeFile("build/report-v1.md", "one")
	h.writeFile("build/report-v2.md", "two")

	for round := 1; round <= 2; round++ {
		stages := h.svc.buildStatus(context.Background()).Stages
		if rev.readCount() != round {
			t.Fatalf("round %d: %d configuration reads in total, want one per response", round, rev.readCount())
		}
		if len(stages) != 1 || stages[0].Name != fmt.Sprintf("build v%d", round) {
			t.Fatalf("round %d: stages = %+v, want build v%d", round, stages, round)
		}
		var declared []string
		for _, a := range stages[0].Artifacts {
			if a.Kind == kindDeclared {
				declared = append(declared, a.Name)
			}
		}
		if want := []string{fmt.Sprintf("report-v%d", round)}; !slices.Equal(declared, want) {
			t.Fatalf("round %d: declared artifacts = %v, want %v", round, declared, want)
		}
	}
}

// An old verify notice has no name; the MCP status still reports its phase.
func TestStatusLegacyVerifyNoticeHasPhase(t *testing.T) {
	h := newHarness(t, "")
	h.run.setStatus("build", state.StatusRunning)
	implstagefiles.AppendNotice(h.dir, "build", string(bus.EventVerifyStarted), map[string]any{"step": 1, "kind": "agent", "command": "codex"})

	got := h.svc.buildStatus(context.Background()).Stages
	if len(got) != 1 || got[0].Verify != "running" {
		t.Fatalf("stages = %+v, want build with verify running", got)
	}
}

// jsonKeys returns the raw JSON value per key; a missing optional key stays missing.
func jsonKeys(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
