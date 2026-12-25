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

// StageView joins event-log state, StageConfig and on-disk artifacts for
// GET /api/status. ShowPlan and ShowDialog define dashboard panel visibility.
type StageView struct {
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Status      state.StageStatus `json:"status"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Interactive bool              `json:"interactive"`
	Autonomous  bool              `json:"autonomous"`
	AutoApprove bool              `json:"auto_approve"`
	HasDialog   bool              `json:"has_dialog"`
	// IsScript — статический конфиг флоу: нужен фронту, чтобы скрывать пункт "Pause" в кебаб-меню, пока
	// скриптовая стадия реально выполняется.
	IsScript bool `json:"is_script"`
	// PausedFrom заполняется только когда Status == paused — панель паузы в дашборде решает по нему, какой
	// текст показать.
	PausedFrom state.StageStatus `json:"paused_from,omitempty"`
	ShowPlan   bool              `json:"show_plan"`
	ShowDialog bool              `json:"show_dialog"`
	// PreNote — текст заметки, прикреплённой к стадии до её старта. Даёт фронту и текст для префилла модалки
	// редактирования, и сигнал для индикатора 📝 «к стадии прикреплена заметка».
	PreNote string `json:"pre_note,omitempty"`
	// Buttons — подписи предопределённых кнопок кебаб-меню этой стадии. Пусто, если кнопок нет.
	Buttons []string `json:"buttons,omitempty"`
	// Cost — снапшот стоимости/токенов этой стадии (accounting.CostBundle. Stages[id]).
	Cost *accounting.CostView `json:"cost,omitempty"`
	// Verify — последний durable verify-индикатор из полного notices.jsonl; nil, если verify-событий не было.
	Verify *VerifyView `json:"verify,omitempty"`
	// AwaitingAssistantsBlocked (Этап 7, T7.9) — только при Status == awaiting_assistants: true, если текущий
	// блокирующий required-гейт требует решения человека (needs_changes/failed/cancelled/held помощник), а не
	// просто ждёт, пока помощник доработает (state.AssistantsState.NeedsHumanDecision, T7.7's же
	// классификация). Фронт рисует needs_changes как actionable attention только когда это true.
	AwaitingAssistantsBlocked bool `json:"awaiting_assistants_blocked,omitempty"`
	// Quota — usage-limit wait: only while the stage is awaiting_quota or paused out of such a wait (an unwaitable
	// limit or a manual Pause), the same after a restart because it is read from the journal state.
	Quota *QuotaView `json:"quota,omitempty"`
	// PreCompletion is the recorded pre-completion review round; absent when the stage has none.
	PreCompletion *PreCompletionView `json:"pre_completion,omitempty"`
	// PreCompletionBlocked is true only while the round waits for a person (awaiting_pre_completion + needs_decision).
	PreCompletionBlocked bool `json:"pre_completion_blocked,omitempty"`
	// Timing is the stage's time ledger; it does not depend on accounting.
	Timing *StageTimingView `json:"timing,omitempty"`
	// DeclaredAssistants are the helpers flow.yaml declares for the stage; absent while collaboration is off.
	DeclaredAssistants []DeclaredAssistant `json:"declared_assistants,omitempty"`
	// StagesFrom marks an insertion point: the plan file whose stages it adds. It runs no agent.
	StagesFrom string `json:"stages_from,omitempty"`
	// Hidden stages are neither shown nor counted for a person; only an insertion point can be hidden.
	Hidden bool `json:"hidden,omitempty"`
	// FailureReason is why an insertion point failed: it has no agent whose log or feed would tell.
	FailureReason string `json:"failure_reason,omitempty"`
}

// PreCompletionView is the client form of state.PreCompletionRound.
type PreCompletionView = stagestatus.PreCompletionView

// StageTimingView is the client form of state.StageTiming. The sums are present only for a started stage with
// complete data (Complete); Open is the stored open interval, the client adds its live part.
type StageTimingView struct {
	Started  bool `json:"started"`
	Complete bool `json:"complete"`
	*StageTimeSums
	Open *StageTimeOpen `json:"open,omitempty"`
}

// StageTimeSums are the closed intervals per kind in milliseconds; zeros are kept to tell "0" from "unknown".
type StageTimeSums struct {
	WorkMs       int64 `json:"work_ms"`
	ApprovalMs   int64 `json:"approval_ms"`
	HelpersMs    int64 `json:"helpers_ms"`
	BackoffMs    int64 `json:"backoff_ms"`
	SchedulingMs int64 `json:"scheduling_ms"`
	PausedMs     int64 `json:"paused_ms"`
}

// StageTimeOpen is the interval still running since Since (RFC3339 UTC).
type StageTimeOpen struct {
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
}

// newStageTimingView projects the ledger without reclassifying: a stage is never "open" unless the journal state
// stored an open interval for it.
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

// QuotaView is the shared dashboard view of a usage-limit wait, for a stage and for a parked helper task.
type QuotaView = stagestatus.QuotaView

// NewQuotaView projects a park for clients; nil for no park or a quota that no longer describes a wait.
func NewQuotaView(q *state.QuotaWait) *QuotaView { return stagestatus.NewQuotaView(q) }

// VerifyView отражает последний verify_started как running, verify_result как verdict либо error; новый
// проход снова даёт running.
type VerifyView struct {
	Step    int    `json:"step"`
	Kind    string `json:"kind,omitempty"`
	Name    string `json:"name,omitempty"`
	Command string `json:"command"`
	// CommandName names the executor of an AI step; a shell step has none.
	CommandName string `json:"command_name,omitempty"`
	// Phase ∈ {"running","pass","needs_changes","inconclusive","error"}.
	Phase string `json:"phase"`
}

// BuildStageViews joins event-log state, static configuration and on-disk artifacts. Ordering is
// display-only: rs.StageOrder remains unchanged.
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
		// PlanPanel нужен failed/paused стадиям ради Retry/Continue, а awaiting_quota — ради причины ожидания и
		// Pause → Continue, включая autonomous и script без plan.md.
		showPlan := (st.Status != state.StatusPending && !isScript && !autonomous && cfg.StagesFrom == "") ||
			st.Status == state.StatusFailed || st.Status == state.StatusPaused || st.Status == state.StatusAwaitingQuota
		// ShowDialog резервирует строку под DialogChannel в лейауте. interactive/autonomous сами по себе панель
		// БОЛЬШЕ не открывают — раньше это и порождало пустую дыру.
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

// hiddenPoints are the insertion points left out of every list of stages, as in the status.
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

// lastFailure is the reason the journal gives for the last failure of the stage in rs, without secrets. The journal is
// read after rs and may hold a later one.
func (s *Server) lastFailure(rs state.RunState, stageID string) string {
	history, _ := s.store.History() // without it the stage is shown as failed for no named reason
	for _, t := range slices.Backward(history) {
		if t.Seq <= rs.LastSeq && t.StageID == stageID && t.To == state.StatusFailed {
			return s.redact(t.Reason)
		}
	}
	return ""
}

// DisplayOrder is the order both transports show the stages in: every stage after its depends_on. The run lists the
// stages of an insertion point right after it, so a flow with one keeps to that list: no other branch splits them.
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

// latestVerifyByStage adds the HTTP-only fields to the shared verify read.
func latestVerifyByStage(runDir string) map[string]*VerifyView {
	shared := stagestatus.LatestVerify(runDir)
	views := make(map[string]*VerifyView, len(shared))
	for id, v := range shared {
		views[id] = &VerifyView{Step: v.Step, Kind: v.Kind, Name: v.Name, Command: v.Command, Phase: v.Phase}
	}
	return views
}

// VerifyView.Phase values.
const (
	VerifyPhaseRunning           = stagestatus.VerifyPhaseRunning
	VerifyPhasePass              = stagestatus.VerifyPhasePass
	VerifyPhaseAcceptedStalemate = stagestatus.VerifyPhaseAcceptedStalemate
	VerifyPhaseNeedsChanges      = stagestatus.VerifyPhaseNeedsChanges
	VerifyPhaseInconclusive      = stagestatus.VerifyPhaseInconclusive
	VerifyPhaseError             = stagestatus.VerifyPhaseError
)
