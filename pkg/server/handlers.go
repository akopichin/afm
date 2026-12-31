package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/akopichin/afm-engine/engine"
	implexecutor "github.com/akopichin/afm-engine/engine/inspection/executor"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/mcp"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/contracts/timezone"
	"github.com/akopichin/afm/internal/runfile"
)

const (
	keyStageID = "stage_id"
	keyStatus  = "status"
)

func writeStageStatus(w http.ResponseWriter, status, stageID string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{keyStatus: status, keyStageID: stageID})
}

type statusResponse struct {
	FlowName string `json:"flow_name"`
	Version  string `json:"version,omitempty"`
	// Им же назван разговор бокового агента и по нему Team хранит курсоры непрочитанного, поэтому есть и без агента.
	RunID                string          `json:"run_id,omitempty"`
	StartedAt            time.Time       `json:"started_at"`
	RunStatus            state.RunStatus `json:"run_status,omitempty"`
	EndedAt              *time.Time      `json:"ended_at,omitempty"`
	ElapsedAccumulatedMs int64           `json:"elapsed_accumulated_ms"`
	ElapsedSince         *time.Time      `json:"elapsed_since,omitempty"`
	Description          string          `json:"description,omitempty"`
	Stages               []StageView     `json:"stages"`
	LastSeq              uint64          `json:"last_seq"`
	IdleAccumulatedMs    int64           `json:"idle_accumulated_ms"`
	IdleSince            *time.Time      `json:"idle_since,omitempty"`
	BackoffAccumulatedMs int64           `json:"backoff_accumulated_ms"`
	BackoffOpenSince     []time.Time     `json:"backoff_open_since,omitempty"`
	Capabilities         capabilities    `json:"capabilities"`
	// Всегда присутствует и не зависит от capabilities.collaboration: по нему сервер решает, доступен ли Board.
	CollaborationMode assistants.CollaborationMode `json:"collaboration_mode"`
	// Always present so the client fallback needs no default of its own.
	UnknownCommandName string `json:"unknown_command_name"`
	// Всегда присутствует и не зависит от capabilities.collaboration.
	HideAttachHelpers bool `json:"hide_attach_helpers"`
	// Omitted when add-stage is off; the dashboard uses it to detect a stale preview.
	GraphRevision int64 `json:"graph_revision,omitempty"`
	// "none"|"paused"|"resuming", plus the stages this round holds paused.
	FlowPauseState   string   `json:"flow_pause_state"`
	FlowPausedStages []string `json:"flow_paused_stages,omitempty"`
	// Empty TimeZone means unknown, not UTC; the offset is a current snapshot, used only without a name.
	TimeZone         string `json:"time_zone"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
	// Опускаются все четыре, когда Server.accounting == nil.
	RunCost         *accounting.CostView       `json:"run_cost,omitempty"`
	RunOverheadCost *accounting.CostView       `json:"run_overhead_cost,omitempty"`
	CoverageIssues  []accounting.CoverageIssue `json:"coverage_issues,omitempty"`
	Accounting      *accountingHealth          `json:"accounting,omitempty"`
	// Детали в /api/usage/analytics.
	Analytics *UsageAnalyticsStatus `json:"analytics,omitempty"`
}

// Healthy storage can still have no coverage.
type accountingHealth struct {
	Health  string `json:"health"`
	HasData bool   `json:"has_data"`
	// Только денежные величины; токены показываются всегда.
	ShowMoney bool `json:"show_money"`
}

type capabilities struct {
	FileBrowser   bool `json:"file_browser"`
	SideAgent     bool `json:"side_agent"`
	Collaboration bool `json:"collaboration"`
	AddStage      bool `json:"add_stage"`
	// UsageAnalytics: подключён ли endpoint, а не есть ли данные.
	UsageAnalytics bool `json:"usage_analytics"`
	// BudgetExport: можно ли сохранять лимит в flow.yaml.
	Budgets             bool `json:"budgets"`
	BudgetExport        bool `json:"budget_export"`
	ConditionalApproval bool `json:"conditional_approval"`
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	rs := s.store.Snapshot()

	// One CostSnapshot feeds both stage views and run-level fields.
	var stageCosts map[string]*accounting.CostView
	resp := statusResponse{
		FlowName:             rs.FlowName,
		Version:              s.version,
		StartedAt:            rs.StartedAt,
		RunStatus:            rs.RunStatus,
		EndedAt:              rs.EndedAt,
		ElapsedAccumulatedMs: rs.ElapsedAccumulatedMs,
		ElapsedSince:         rs.ElapsedSince(),
		Description:          s.Description,
		LastSeq:              rs.LastSeq,
		IdleAccumulatedMs:    rs.IdleAccumulatedMs,
		IdleSince:            rs.IdleSince(),
		BackoffAccumulatedMs: rs.BackoffAccumulatedMs,
		BackoffOpenSince:     rs.BackoffOpenSince(),
		CollaborationMode:    s.collaborationMode,
		UnknownCommandName:   s.unknownCommandName,
		HideAttachHelpers:    s.hideAttachHelpers,
	}
	if s.accounting != nil {
		bundle := s.accounting.CostSnapshot()
		stageCosts = bundle.Stages
		resp.RunCost = bundle.Run
		resp.RunOverheadCost = bundle.Overhead
		resp.CoverageIssues = bundle.Issues
		resp.Accounting = &accountingHealth{Health: string(bundle.Health), HasData: bundle.HasData, ShowMoney: s.showMoney}
	}
	resp.Stages = BuildStageViews(rs, s.runDir, s.stageConfigs(), stageCosts)
	for i := range resp.Stages {
		// Declarations are part of the collaboration capability.
		if s.assistantProfiles == nil {
			resp.Stages[i].DeclaredAssistants = nil
		}
		if v := resp.Stages[i].Verify; v != nil {
			v.CommandName = verifyCommandName(v.Kind, v.Command, s.commandName)
		}
		if v := &resp.Stages[i]; v.StagesFrom != "" && v.Status == state.StatusFailed {
			v.FailureReason = s.lastFailure(rs, v.ID)
		}
	}
	resp.Capabilities.FileBrowser = s.workspace != nil && len(s.workspace.Roots()) > 0
	resp.Capabilities.SideAgent = s.sideAgent != nil
	resp.Capabilities.Collaboration = s.assistantProfiles != nil
	resp.Capabilities.AddStage = s.graphActions != nil
	resp.Capabilities.Budgets = s.budgets != nil
	resp.Capabilities.ConditionalApproval = s.approval != nil
	resp.Capabilities.BudgetExport = s.budgets != nil && s.budgetExport != nil
	if s.usageAnalytics != nil {
		resp.Capabilities.UsageAnalytics = true
		facts := s.usageAnalytics.Facts()
		counts := facts.Counts()
		resp.Analytics = &UsageAnalyticsStatus{Revision: facts.Revision(), Mode: s.usageMode, Models: counts.Models, Agents: counts.Agents}
	}
	if s.graphActions != nil {
		resp.GraphRevision = s.graphActions.GraphRevision()
	}
	resp.RunID = s.runID()
	if s.reviewState != nil {
		st, owners := s.reviewState()
		resp.FlowPauseState = st
		resp.FlowPausedStages = owners
	} else {
		resp.FlowPauseState = reviewStateNone
	}
	// Native runs use the local zone; Docker re-exec uses the host transport.
	var hostTZ timezone.Info
	if config.ReExecedIntoContainer() {
		hostTZ = timezone.FromTransport()
	} else {
		hostTZ = timezone.Host()
	}
	resp.TimeZone = hostTZ.Name
	resp.UTCOffsetMinutes = hostTZ.OffsetMinutes
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// Same bound MCP reads a plan with.
const maxPlanBytes = 4 << 20

func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	stageID := extractStageID(r.URL.Path, "/api/stages/", "/plan")
	if !isValidStageID(stageID) {
		http.Error(w, "invalid stage id", http.StatusBadRequest)
		return
	}
	data, err := readRunFile(s.runDir, stageID+"/plan.md", maxPlanBytes)
	if errors.Is(err, runfile.ErrTooLarge) {
		http.Error(w, "plan too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "plan not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write(data) //nolint:gosec // G705: data read from server-side file, not user input
}

// On failure the response is already written.
func stageCommandID(w http.ResponseWriter, r *http.Request, suffix string) (string, bool) {
	stageID := extractStageID(r.URL.Path, "/api/stages/", suffix)
	if !isValidStageID(stageID) {
		writeErrorMessage(w, http.StatusBadRequest, "invalid_stage_id", "invalid stage id")
		return "", false
	}
	return stageID, true
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/approve")
	if !ok {
		return
	}
	if err := s.actions.Approve(r.Context(), stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "approved", stageID)
}

type reviseRequest struct {
	Feedback string `json:"feedback"`
}

func (s *Server) handleRevise(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/revise")
	if !ok {
		return
	}
	if err := s.actions.CheckRevise(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	var req reviseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "invalid request body")
		return
	}
	if err := s.actions.Revise(r.Context(), stageID, req.Feedback); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "revised", stageID)
}

type stageNoteRequest struct {
	Note string `json:"note"`
}

// Пустой текст удаляет заметку.
func (s *Server) handleStageNote(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/note")
	if !ok {
		return
	}
	if err := s.actions.CheckPreNote(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	var req stageNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "invalid request body")
		return
	}
	if err := s.actions.SetPreNote(stageID, req.Note); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "noted", stageID)
}

type stageButtonRequest struct {
	Name string `json:"name"`
}

// The engine resolves the prompt from the label.
func (s *Server) handleStageButton(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/button")
	if !ok {
		return
	}
	if err := s.actions.CheckButton(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	var req stageButtonRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "invalid request body")
		return
	}
	if err := s.actions.Button(r.Context(), stageID, req.Name); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "button", stageID)
}

func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/retry")
	if !ok {
		return
	}
	if err := s.actions.Retry(r.Context(), stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "retried", stageID)
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/pause")
	if !ok {
		return
	}
	if err := s.actions.Pause(r.Context(), stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, reviewStatePaused, stageID)
}

func (s *Server) handleContinue(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/continue")
	if !ok {
		return
	}
	if err := s.actions.Continue(r.Context(), stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "continued", stageID)
}

const maxLimitResetBodyBytes = 4 << 10

func (s *Server) handleLimitReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLimitResetBodyBytes)).Decode(&req); err != nil || req.Provider == "" {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "provider is required")
		return
	}
	woken, err := s.actions.ResetLimit(r.Context(), req.Provider)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"woken": woken})
}

func (s *Server) handleRetryHook(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/retry-hook")
	if !ok {
		return
	}
	if s.secondary == nil {
		writeErrorMessage(w, http.StatusNotImplemented, "not_supported", "retry-hook not supported")
		return
	}
	if err := s.secondary.RetryHook(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "retried", stageID)
}

// No status check, see handleRetryHook.
func (s *Server) handleSkipHook(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/skip-hook")
	if !ok {
		return
	}
	if s.secondary == nil {
		writeErrorMessage(w, http.StatusNotImplemented, "not_supported", "skip-hook not supported")
		return
	}
	if err := s.secondary.SkipHook(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	writeStageStatus(w, "skipped", stageID)
}

func (s *Server) handleDialogGet(w http.ResponseWriter, r *http.Request) {
	stageID := extractStageID(r.URL.Path, "/api/stages/", "/dialog")
	if !isValidStageID(stageID) {
		http.Error(w, "invalid stage id", http.StatusBadRequest)
		return
	}
	stageDir := filepath.Join(s.runDir, stageID)
	out := buildDialogEntries(stageDir, s.stageConfig(stageID).Interactive)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

const typeAgentText = "agent_text"

// Пустой Type: вопрос/ответ из ask_user; typeAgentText: заполнен Text.
type dialogUIEntry struct {
	Type         string   `json:"type,omitempty"`
	Text         string   `json:"text,omitempty"`
	ID           string   `json:"id,omitempty"`
	Phase        string   `json:"phase"`
	TS           string   `json:"ts,omitempty"`
	Question     string   `json:"question,omitempty"`
	Options      []string `json:"options,omitempty"`
	AllowCustom  bool     `json:"allow_custom"`
	Answer       *string  `json:"answer,omitempty"`
	AnswerTS     string   `json:"answer_ts,omitempty"`
	FromOptions  bool     `json:"from_options,omitempty"`
	AutoAnswered bool     `json:"auto_answered,omitempty"`
}

func buildDialogEntries(stageDir string, serialize bool) []dialogUIEntry {
	var out []dialogUIEntry
	for _, p := range flow.Phases() {
		entries, err := mcp.ReadDialog(mcp.DialogPath(stageDir, string(p)))
		if err != nil || len(entries) == 0 {
			continue
		}
		byID := make(map[string]mcp.Entry, len(entries))
		for _, e := range entries {
			byID[e.ID] = e
		}
		emitted := map[string]bool{}
		for _, logName := range flow.PhaseStreamLogs(p) {
			for _, it := range implexecutor.DialogTranscript(filepath.Join(stageDir, logName)) {
				if it.Text != "" {
					out = append(out, dialogUIEntry{Type: typeAgentText, Phase: string(p), Text: it.Text})
					continue
				}
				e, ok := byID[it.AskUserID]
				if !ok {
					continue
				}
				emitted[e.ID] = true
				out = append(out, questionUIEntry(string(p), e))
			}
		}
		// Вопросы, не найденные в stream-логе, добавляем в конце фазы.
		for _, e := range entries {
			if !emitted[e.ID] {
				out = append(out, questionUIEntry(string(p), e))
			}
		}
	}
	// Unanswered вопрос показываем всегда, даже если poller ещё не дописал его в dialog.jsonl.
	if pending, perr := mcp.FindUnansweredQuestions(stageDir); perr == nil {
		haveID := make(map[string]bool, len(out))
		for _, e := range out {
			if e.ID != "" {
				haveID[e.ID] = true
			}
		}
		for _, q := range pending {
			if haveID[q.ID] {
				continue
			}
			// Malformed question.json is mid-retry or possibly a torn read.
			if q.Malformed {
				continue
			}
			out = append(out, dialogUIEntry{
				Phase: q.Phase, ID: q.ID, Question: q.Question,
				Options: q.Options, AllowCustom: q.AllowCustom,
			})
			haveID[q.ID] = true
		}
	}
	if !serialize {
		return out
	}

	// Interactive stages show at most one open question, the oldest unanswered; fail closed on error.
	cur, hasCur, curErr := mcp.CurrentQuestion(stageDir)
	if curErr != nil {
		log.Printf("WARN: dialog current-question lookup failed for %s: %v", stageDir, curErr) //nolint:gosec // G706: stageDir built from a validated stageID (isValidStageID)
		hasCur = false
	}
	showCur := hasCur && !cur.Malformed

	// An answered entry with a reused id must not block adding it.
	haveUnansweredCur := false
	for _, e := range out {
		if e.Type != typeAgentText && e.Phase == cur.Phase && e.ID == cur.ID && e.Answer == nil {
			haveUnansweredCur = true
			break
		}
	}
	if showCur && !haveUnansweredCur {
		out = append(out, dialogUIEntry{
			Phase: cur.Phase, ID: cur.ID, Question: cur.Question,
			Options: cur.Options, AllowCustom: cur.AllowCustom,
		})
	}

	// Drops transcript duplicates of the current question.
	filtered := out[:0]
	keptCur := false
	for _, e := range out {
		isUnanswered := e.Type != typeAgentText && e.ID != "" && e.Answer == nil
		if isUnanswered {
			isCur := showCur && e.Phase == cur.Phase && e.ID == cur.ID
			if !isCur || keptCur {
				continue
			}
			keptCur = true
		}
		filtered = append(filtered, e)
	}
	return filtered
}

func questionUIEntry(phase string, e mcp.Entry) dialogUIEntry {
	return dialogUIEntry{
		ID: e.ID, Phase: phase, TS: e.TS, Question: e.Question,
		Options: e.Options, AllowCustom: e.AllowCustom,
		Answer: e.Answer, AnswerTS: e.AnswerTS, FromOptions: e.FromOptions,
		AutoAnswered: e.AutoAnswered,
	}
}

type dialogAnswerRequest struct {
	ID          string `json:"id"`
	Phase       string `json:"phase"`
	Answer      string `json:"answer"`
	FromOptions bool   `json:"from_options"`
}

func (s *Server) handleDialogAnswer(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/dialog/answer")
	if !ok {
		return
	}
	var req dialogAnswerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "invalid request body")
		return
	}
	if err := s.actions.Answer(stageID, req.Phase, req.ID, req.Answer, req.FromOptions); err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{keyStatus: "ok"})
}

func (s *Server) handleDialogCancel(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/dialog/cancel")
	if !ok {
		return
	}
	if err := s.actions.CancelDialog(stageID); err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{keyStatus: "cancelled"})
}

func extractStageID(path, prefix, suffix string) string {
	path = strings.TrimPrefix(path, prefix)
	path = strings.TrimSuffix(path, suffix)
	return path
}

func isValidStageID(id string) bool { return engine.ValidStageID(id) }

func ValidStageID(id string) bool { return isValidStageID(id) }

var safeArtifactNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func isValidArtifactName(name string) bool {
	if name == "" || strings.Contains(name, "..") {
		return false
	}
	return safeArtifactNameRe.MatchString(name)
}

// При боковом агенте совпадает с id его разговора.
func (s *Server) runID() string {
	if s.sideAgent != nil {
		return s.sideAgent.ConversationID()
	}
	if s.runDir != "" {
		return filepath.Base(s.runDir)
	}
	return ""
}
