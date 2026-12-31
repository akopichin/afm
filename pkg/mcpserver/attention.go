package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/mcp"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
	"github.com/akopichin/afm/pkg/server"
)

// Each type is a distinct reason the run waits for a person, so clients never guess a cause from a status.
const (
	actionQuestion       = "question"
	actionApproval       = "approval"
	actionFailed         = "failed"
	actionHookFailed     = "hook_failed"
	actionPaused         = "paused"
	actionQuota          = "quota"
	actionAssistants     = "assistants_blocked"
	actionBudgetHold     = "budget_hold"
	reasonPreCompletion  = "pre_completion"
	toolActionReply      = "reply"
	toolActionApprove    = "approve"
	toolActionRevise     = "revise"
	toolActionRetry      = "retry"
	toolActionContinue   = "continue"
	toolActionPause      = "pause"
	toolActionBudgetSet  = "budget_adjust"
	toolActionBudgetCont = "budget_resume"
)

// ID is stable while the cause stays the same, so a client can tell a new request from a seen one.
type pendingAction struct {
	ID             string   `json:"id"`
	Type           string   `json:"type"`
	StageID        string   `json:"stage_id,omitempty"`
	Scope          string   `json:"scope,omitempty"`
	Revision       string   `json:"revision,omitempty"`
	Phase          string   `json:"phase,omitempty"`
	QuestionID     string   `json:"question_id,omitempty"`
	Question       string   `json:"question,omitempty"`
	Options        []string `json:"options,omitempty"`
	AllowCustom    *bool    `json:"allow_custom,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	AllowedActions []string `json:"allowed_actions"`
	// MCP resource URIs worth reading before deciding.
	Resources []string `json:"resources,omitempty"`
}

// No progress percentage: stages differ too much in size for one to mean anything.
type attentionModel struct {
	RunStatus         state.RunStatus `json:"run_status"`
	AttentionRequired bool            `json:"attention_required"`
	PendingActions    []pendingAction `json:"pending_actions"`
	Counts            map[string]int  `json:"counts"`
	ActiveStages      []string        `json:"active_stages"`
}

var activeStatuses = []state.StageStatus{
	state.StatusPlanning, state.StatusRunning, state.StatusRevising, state.StatusRetrying,
}

// Fails while the run shuts down: without holds and approvals a model would say nothing is left to do.
func (s *Service) buildAttention(ctx context.Context, rs state.RunState, configs map[string]server.StageConfig) (attentionModel, error) {
	views, err := s.budgetViews(ctx)
	if err != nil {
		return attentionModel{}, err
	}
	model := attentionModel{
		RunStatus:      rs.RunStatus,
		PendingActions: []pendingAction{},
		Counts:         map[string]int{},
		ActiveStages:   []string{},
	}
	ids := slices.Clone(rs.StageOrder)
	for id := range rs.Stages {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		st := rs.Stages[id]
		if stagestatus.HidesPoint(configs[id].StagesFrom, st.Status) {
			continue
		}
		model.Counts[string(st.Status)]++
		if slices.Contains(activeStatuses, st.Status) {
			model.ActiveStages = append(model.ActiveStages, id)
		}
		actions, err := s.stageActions(ctx, id, st, rs, views)
		if err != nil {
			return attentionModel{}, err
		}
		model.PendingActions = append(model.PendingActions, actions...)
	}
	model.PendingActions = append(model.PendingActions, s.budgetActions(views)...)
	model.AttentionRequired = len(model.PendingActions) > 0
	return model, nil
}

func (s *Service) budgetViews(ctx context.Context) ([]budget.View, error) {
	if s.cfg.Budgets == nil {
		return nil, nil
	}
	return s.cfg.Budgets.List(ctx)
}

// Usually one action; a paused stage keeps its open question answerable.
func (s *Service) stageActions(ctx context.Context, id string, st state.StageState, rs state.RunState, views []budget.View) ([]pendingAction, error) {
	facts := stagestatus.Project(rs, id, stagestatus.Settings{})
	action := pendingAction{StageID: id, AllowedActions: []string{}}
	switch st.Status {
	case state.StatusAwaitingUserInput:
		return s.questionActions(id), nil
	case state.StatusAwaitingApproval:
		action.Type = actionApproval
		if err := s.approvalAction(ctx, &action); err != nil {
			return nil, err
		}
	case state.StatusFailed:
		action.Type = actionFailed
		s.allow(&action, GroupStages, toolActionRetry)
	case state.StatusHookFailed:
		action.Type = actionHookFailed
	case state.StatusPaused:
		action.Type = actionPaused
		action.Reason = string(st.PausedFrom)
		// The engine refuses a manual Continue under a budget hold; resuming the budget continues it.
		if hold := stageHold(views, id); hold != nil {
			action.Reason, action.Scope = string(hold.Reason), string(hold.Scope)
		} else {
			s.allow(&action, GroupStages, toolActionContinue)
		}
		if st.PausedFrom == state.StatusAwaitingUserInput {
			return append([]pendingAction{withID(action)}, s.questionActions(id)...), nil
		}
	case state.StatusAwaitingQuota:
		action.Type = actionQuota
		if st.Quota != nil {
			action.Reason = st.Quota.PauseReason
		}
		s.allow(&action, GroupStages, toolActionPause)
	case state.StatusAwaitingAssistants:
		if !facts.AssistantsBlocked {
			return nil, nil
		}
		action.Type = actionAssistants
	case state.StatusAwaitingPreCompletion:
		// A running review is machine work, not the person's decision.
		if !facts.PreCompletionBlocked {
			return nil, nil
		}
		action.Type = actionAssistants
		action.Reason = reasonPreCompletion
	default:
		return nil, nil
	}
	return []pendingAction{withID(action)}, nil
}

func withID(action pendingAction) pendingAction {
	if action.ID == "" {
		action.ID = action.StageID + ":" + action.Type
	}
	return action
}

// An unreadable question file is picked up by the dialog poller on a later tick.
func (s *Service) questionActions(id string) []pendingAction {
	q, ok, err := mcp.CurrentQuestion(filepath.Join(s.cfg.RunDir, id))
	if err != nil || !ok || q.Malformed {
		return nil
	}
	allowCustom := q.AllowCustom
	action := pendingAction{
		ID:   id + ":" + actionQuestion + ":" + q.Phase + ":" + q.ID,
		Type: actionQuestion, StageID: id, AllowedActions: []string{},
		Phase: q.Phase, QuestionID: q.ID, Question: s.redact(q.Question),
		Options: s.redactAll(q.Options), AllowCustom: &allowCustom,
	}
	s.allow(&action, GroupReply, toolActionReply)
	return []pendingAction{action}
}

// No snapshot, no approve (never the revisionless one). A closed engine fails the whole model.
func (s *Service) approvalAction(ctx context.Context, action *pendingAction) error {
	s.allow(action, GroupStages, toolActionRevise)
	if s.cfg.Approval == nil {
		action.Reason = control.CodeApprovalUnavailable
		return nil
	}
	_, revision, err := s.reviewedPlan(ctx, action.StageID)
	if err != nil {
		te := toolError(err)
		if te.Kind == kindClosed {
			return te
		}
		action.Reason = te.Code
		return nil
	}
	action.Revision = revision
	action.ID = action.StageID + ":" + actionApproval + ":" + action.Revision
	action.Resources = []string{planURI(s.runID, action.StageID, action.Revision)}
	s.allow(action, GroupApprove, toolActionApprove)
	return nil
}

// The stage's own hold or the run's, the scopes the engine checks.
func stageHold(views []budget.View, stageID string) *budget.Hold {
	for _, scope := range []budget.ScopeID{budget.StageScope(stageID), budget.RunScope()} {
		if i := slices.IndexFunc(views, func(v budget.View) bool { return v.Scope == scope && v.Hold != nil }); i >= 0 {
			return views[i].Hold
		}
	}
	return nil
}

// A scope held through another is acted on at Hold.Scope.
func (s *Service) budgetActions(views []budget.View) []pendingAction {
	var out []pendingAction
	for _, v := range views {
		if v.Hold == nil || (v.Hold.Scope != "" && v.Hold.Scope != v.Scope) {
			continue
		}
		action := pendingAction{
			ID:             "budget:" + string(v.Scope) + ":" + string(v.Hold.Reason),
			Type:           actionBudgetHold,
			Scope:          string(v.Scope),
			Revision:       revisionString(v.Revision),
			Reason:         string(v.Hold.Reason),
			AllowedActions: []string{},
		}
		if stageID, ok := strings.CutPrefix(string(v.Scope), string(budget.ScopeStage)+":"); ok {
			action.StageID = stageID
		}
		for _, a := range v.Actions {
			switch a {
			case budget.ActionUpdate:
				s.allow(&action, GroupBudget, toolActionBudgetSet)
			case budget.ActionResume:
				s.allow(&action, GroupBudget, toolActionBudgetCont)
			default:
				// save_to_yaml has no MCP tool.
			}
		}
		out = append(out, action)
	}
	return out
}

func (s *Service) allow(action *pendingAction, group Group, names ...string) {
	if s.cfg.Groups.Has(group) {
		action.AllowedActions = append(action.AllowedActions, names...)
	}
}

// "v1:<run_id>:<digest>": the digest changes exactly when the model does.
func (s *Service) cursorOf(model attentionModel) string {
	raw, _ := json.Marshal(model) // plain data; cannot fail
	sum := sha256.Sum256(raw)
	return cursorPrefix + s.runID + ":" + hex.EncodeToString(sum[:8])
}

const (
	cursorPrefix = "v1:"
	// Hex length of the 8-byte digest.
	cursorDigestLen = 16
)

func (s *Service) cursorBelongs(cursor string) bool {
	digest, ok := strings.CutPrefix(cursor, cursorPrefix+s.runID+":")
	if !ok || len(digest) != cursorDigestLen {
		return false
	}
	for _, c := range digest {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
