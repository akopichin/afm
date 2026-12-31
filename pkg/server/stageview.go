package server

import (
	"github.com/akopichin/afm/contracts/state"

	"os"
	"path/filepath"
	"slices"
	"time"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/mcp"
	"github.com/akopichin/afm/internal/stagestatus"
)

// ShowPlan and ShowDialog define dashboard panel visibility.
type StageView struct {
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Status      state.StageStatus `json:"status"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Interactive bool              `json:"interactive"`
	Autonomous  bool              `json:"autonomous"`
	AutoApprove bool              `json:"auto_approve"`
	HasDialog   bool              `json:"has_dialog"`
	// Фронт по нему скрывает Pause, пока выполняется скрипт.
	IsScript bool `json:"is_script"`
	// Только при Status == paused.
	PausedFrom state.StageStatus    `json:"paused_from,omitempty"`
	ShowPlan   bool                 `json:"show_plan"`
	ShowDialog bool                 `json:"show_dialog"`
	PreNote    string               `json:"pre_note,omitempty"`
	Buttons    []string             `json:"buttons,omitempty"`
	Cost       *accounting.CostView `json:"cost,omitempty"`
	// Из полного notices.jsonl; nil, если verify-событий не было.
	Verify *VerifyView `json:"verify,omitempty"`
	// Только при awaiting_assistants: гейт ждёт решения человека, а не доработки помощника.
	AwaitingAssistantsBlocked bool `json:"awaiting_assistants_blocked,omitempty"`
	// Only while awaiting_quota or paused out of that wait; read from the journal, so it survives a restart.
	Quota         *QuotaView         `json:"quota,omitempty"`
	PreCompletion *PreCompletionView `json:"pre_completion,omitempty"`
	// True only while the round waits for a person (awaiting_pre_completion + needs_decision).
	PreCompletionBlocked bool `json:"pre_completion_blocked,omitempty"`
	// Does not depend on accounting.
	Timing *StageTimingView `json:"timing,omitempty"`
	// Absent while collaboration is off.
	DeclaredAssistants []DeclaredAssistant `json:"declared_assistants,omitempty"`
	// The plan file whose stages the insertion point adds; it runs no agent.
	StagesFrom string `json:"stages_from,omitempty"`
	// Hidden stages are neither shown nor counted; only an insertion point can be hidden.
	Hidden bool `json:"hidden,omitempty"`
	// An insertion point has no agent log or feed to say why it failed.
	FailureReason string `json:"failure_reason,omitempty"`
}

type PreCompletionView = stagestatus.PreCompletionView

// Sums only for a started stage with Complete data; Open is the stored interval, the client adds the live part.
type StageTimingView struct {
	Started  bool `json:"started"`
	Complete bool `json:"complete"`
	*StageTimeSums
	Open *StageTimeOpen `json:"open,omitempty"`
}

// Milliseconds; zeros are kept to tell "0" from "unknown".
type StageTimeSums struct {
	WorkMs       int64 `json:"work_ms"`
	ApprovalMs   int64 `json:"approval_ms"`
	HelpersMs    int64 `json:"helpers_ms"`
	BackoffMs    int64 `json:"backoff_ms"`
	SchedulingMs int64 `json:"scheduling_ms"`
	PausedMs     int64 `json:"paused_ms"`
}

// Since is RFC3339 UTC.
type StageTimeOpen struct {
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
}

// Never "open" unless the journal stored an open interval.
func newStageTimingView(tm state.StageTiming) *StageTimingView {
	switch {
	case !tm.Started:
		return &StageTimingView{Complete: true}
	case tm.Incomplete:
		return &StageTimingView{Started: true}
	}
	view := &StageTimingView{
		Started:  true,
		Complete: true,
		StageTimeSums: &StageTimeSums{
			WorkMs:       tm.WorkMs,
			ApprovalMs:   tm.ApprovalMs,
			HelpersMs:    tm.HelpersMs,
			BackoffMs:    tm.BackoffMs,
			SchedulingMs: tm.SchedulingMs,
			PausedMs:     tm.PausedMs,
		},
	}
	if tm.OpenKind != state.TimeNone {
		view.Open = &StageTimeOpen{Kind: string(tm.OpenKind), Since: tm.OpenSince.UTC()}
	}
	return view
}

type QuotaView = stagestatus.QuotaView

// nil for no park or a quota that no longer describes a wait.
func NewQuotaView(q *state.QuotaWait) *QuotaView { return stagestatus.NewQuotaView(q) }

// verify_started даёт running, verify_result даёт verdict или error; новый проход снова running.
type VerifyView struct {
	Step    int    `json:"step"`
	Kind    string `json:"kind,omitempty"`
	Name    string `json:"name,omitempty"`
	Command string `json:"command"`
	// Empty for a shell step.
	CommandName string `json:"command_name,omitempty"`
	Phase       string `json:"phase"`
}

// Ordering is display-only: rs.StageOrder is not changed.
func BuildStageViews(rs state.RunState, runDir string, stages map[string]StageConfig, stageCosts map[string]*accounting.CostView) []StageView {
	order := DisplayOrder(rs.StageOrder, stages)
	views := make([]StageView, 0, len(order))
	verifyByStage := latestVerifyByStage(runDir)
	for _, id := range order {
		st := rs.Stages[id]
		autonomous := stageIsAutonomous(runDir, id)
		hasDialog := stageHasDialog(runDir, id)
		cfg := stages[id]
		isScript := cfg.IsScript
		// failed/paused нужна панель ради Retry/Continue, awaiting_quota ради причины и Pause, даже без plan.md.
		showPlan := (st.Status != state.StatusPending && !isScript && !autonomous && cfg.StagesFrom == "") ||
			st.Status == state.StatusFailed || st.Status == state.StatusPaused || st.Status == state.StatusAwaitingQuota
		// interactive/autonomous сами по себе панель не открывают, иначе остаётся пустая дыра.
		showDialog := hasDialog || st.Status == state.StatusAwaitingUserInput
		facts := stagestatus.Project(rs, id, stagestatus.Settings{
			Name:                     cfg.Name,
			PreCompletionMaxFailures: cfg.PreCompletionMaxFailures,
			StagesFrom:               cfg.StagesFrom,
		})
		views = append(views, StageView{
			ID:                        facts.ID,
			Name:                      facts.Name,
			Status:                    facts.Status,
			UpdatedAt:                 st.UpdatedAt,
			Interactive:               cfg.Interactive,
			Autonomous:                autonomous,
			AutoApprove:               cfg.AutoApprove,
			HasDialog:                 hasDialog,
			IsScript:                  isScript,
			PausedFrom:                facts.PausedFrom,
			ShowPlan:                  showPlan,
			ShowDialog:                showDialog,
			PreNote:                   implstate.LoadPreNote(filepath.Join(runDir, id)),
			Buttons:                   cfg.Buttons,
			Cost:                      stageCosts[id],
			Verify:                    verifyByStage[id],
			AwaitingAssistantsBlocked: facts.AssistantsBlocked,
			Quota:                     facts.Quota,
			PreCompletion:             facts.PreCompletion,
			PreCompletionBlocked:      facts.PreCompletionBlocked,
			Timing:                    newStageTimingView(st.Timing),
			DeclaredAssistants:        cfg.Assistants,
			StagesFrom:                facts.StagesFrom,
			Hidden:                    facts.Hidden,
		})
	}
	return views
}

func (s *Server) hiddenPoints() map[string]bool {
	hidden := map[string]bool{}
	rs := s.store.Snapshot()
	for id, cfg := range s.stageConfigs() {
		if stagestatus.HidesPoint(cfg.StagesFrom, rs.Stages[id].Status) {
			hidden[id] = true
		}
	}
	return hidden
}

// Without secrets. The journal is read after rs and may hold a later failure.
func (s *Server) lastFailure(rs state.RunState, stageID string) string {
	history, _ := s.store.History() // without it the failure is shown with no reason
	for _, t := range slices.Backward(history) {
		if t.Seq <= rs.LastSeq && t.StageID == stageID && t.To == state.StatusFailed {
			return s.redact(t.Reason)
		}
	}
	return ""
}

// Every stage follows its depends_on; a flow with insertion points keeps the run's list so no branch splits them.
func DisplayOrder(ids []string, stages map[string]StageConfig) []string {
	dependsOn := make(map[string][]string, len(stages))
	hasPoint := false
	for id, cfg := range stages {
		dependsOn[id] = cfg.DependsOn
		hasPoint = hasPoint || cfg.StagesFrom != ""
	}
	return stagestatus.Order(ids, dependsOn, hasPoint)
}

func stageIsAutonomous(runDir, stageID string) bool {
	_, err := os.Stat(filepath.Join(runDir, stageID, "autonomous.flag"))
	return err == nil
}

func stageHasDialog(runDir, stageID string) bool {
	for _, p := range flow.Phases() {
		if _, err := os.Stat(mcp.DialogPath(filepath.Join(runDir, stageID), string(p))); err == nil {
			return true
		}
	}
	return false
}

func latestVerifyByStage(runDir string) map[string]*VerifyView {
	shared := stagestatus.LatestVerify(runDir)
	views := make(map[string]*VerifyView, len(shared))
	for id, v := range shared {
		views[id] = &VerifyView{Step: v.Step, Kind: v.Kind, Name: v.Name, Command: v.Command, Phase: v.Phase}
	}
	return views
}

const (
	VerifyPhaseRunning           = stagestatus.VerifyPhaseRunning
	VerifyPhasePass              = stagestatus.VerifyPhasePass
	VerifyPhaseAcceptedStalemate = stagestatus.VerifyPhaseAcceptedStalemate
	VerifyPhaseNeedsChanges      = stagestatus.VerifyPhaseNeedsChanges
	VerifyPhaseInconclusive      = stagestatus.VerifyPhaseInconclusive
	VerifyPhaseError             = stagestatus.VerifyPhaseError
)
