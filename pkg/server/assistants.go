package server

import (
	stagefiles "github.com/akopichin/afm/contracts/activity"

	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type AssistantTaskView struct {
	ID           string `json:"id"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
	ProfileID    string `json:"profile_id"`
	Title        string `json:"title,omitempty"`
	Mode         string `json:"mode"`
	Trigger      string `json:"trigger"`
	Status       string `json:"status"`
	StatusReason string `json:"status_reason,omitempty"`
	// Depth is 1 for a top-level task, parent+1 for each delegation level.
	Depth int `json:"depth"`
	// Guarantee ("os"/"none") frozen at admission, not the profile's current one.
	ReadonlyEnforcement string `json:"readonly_enforcement,omitempty"`
	// Watcher tasks only. LastCheckpointSeq is absent until the first checkpoint is committed.
	WatchPasses            *int `json:"watch_passes,omitempty"`
	WatchLastCheckpointSeq *int `json:"watch_last_checkpoint_seq,omitempty"`
	// True only if every edge up to the stage is "required"; a required task with false blocks only its parent helper.
	// Ignores stale task-tree generations, which the durable barrier already excludes.
	BlocksRootCompletion bool `json:"blocks_root_completion"`
	// A waived gate reads as closed regardless of status or verdict.
	Waived       bool   `json:"waived,omitempty"`
	WaiverReason string `json:"waiver_reason,omitempty"`
	// Usage-limit park of a queued helper task; absent when not parked.
	Quota *QuotaView `json:"quota,omitempty"`
	// A user-paused task is not continued by the end of its wait or a limit reset.
	PausedByUser bool `json:"paused_by_user,omitempty"`
	// Request queue of an on_message helper; all absent for other triggers.
	ActiveRequestID string `json:"active_request_id,omitempty"`
	PendingRequests int    `json:"pending_requests,omitempty"`
	LastRequestID   string `json:"last_request_id,omitempty"`
	LastOutcome     string `json:"last_outcome,omitempty"`
	Turn            uint64 `json:"turn,omitempty"`
}

type AssistantEventView struct {
	Seq  uint64 `json:"seq"`
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

// AssistantsReader: nil means the capability is off and GET answers 404.
type AssistantsReader interface {
	// Each task appears once, nested under its parent, in a deterministic order.
	TaskTree(stageID string) ([]AssistantTaskView, error)
	// Events strictly after cursor, in seq order.
	TaskEvents(taskID string, cursor uint64, limit int) (events []AssistantEventView, nextCursor uint64, hasMore bool, err error)
	// An unknown task is a not_found rejection; a cursor off a line boundary is stagefiles.ErrInvalidCursor.
	TaskActivity(taskID string, q stagefiles.ActivityQuery) (stagefiles.ActivityPage, error)
}

const defaultAssistantEventsLimit = 100
const maxAssistantEventsLimit = 500

// Title and instruction are free text: bound the read before validating.
const maxAttachBodyBytes = 64 << 10

func (s *Server) routeStageAssistants(w http.ResponseWriter, r *http.Request, stageID string) {
	switch r.Method {
	case http.MethodGet:
		s.handleListAssistants(w, r, stageID)
	case http.MethodPost:
		s.handleAttachAssistant(w, r, stageID)
	default:
		writeErrorCode(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}

func (s *Server) handleListAssistants(w http.ResponseWriter, r *http.Request, stageID string) {
	if s.assistantsReader == nil {
		http.NotFound(w, r)
		return
	}
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	tree, err := s.assistantsReader.TaskTree(stageID)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tasks": tree})
}

func (s *Server) handleAttachAssistant(w http.ResponseWriter, r *http.Request, stageID string) {
	if s.assistantActions == nil {
		http.NotFound(w, r)
		return
	}
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}

	// Only client-trusted fields: command/args/env/cwd/depth have nowhere to land.
	var body struct {
		RequestID   string `json:"request_id"`
		ProfileID   string `json:"profile_id"`
		Title       string `json:"title"`
		Instruction string `json:"instruction"`
		Mode        string `json:"mode"`
		Trigger     string `json:"trigger"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAttachBodyBytes)).Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorCode(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequestBody)
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}

	taskID, err := s.assistantActions.Attach(r.Context(), stageID, AttachRequest{
		RequestID: body.RequestID, ProfileID: body.ProfileID, Title: body.Title,
		Instruction: body.Instruction, Mode: body.Mode, Trigger: body.Trigger,
	})
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"task_id": taskID})
}

const (
	taskActionPause    = "pause"
	taskActionContinue = "continue"
	taskActionCancel   = "cancel"
	// Waive is the one task action with a JSON body ({"reason":"..."}).
	taskActionWaive = "waive"
)

func (s *Server) routeAssistants(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/assistants/")
	segs := strings.Split(path, "/")
	if len(segs) != 2 || segs[0] == "" || segs[1] == "" {
		http.NotFound(w, r)
		return
	}
	taskID, action := segs[0], segs[1]
	if !isValidStageID(taskID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_task_id")
		return
	}

	switch {
	case action == "events" && r.Method == http.MethodGet:
		s.handleAssistantEvents(w, r, taskID)
	case action == "activity" && r.Method == http.MethodGet:
		s.handleAssistantActivity(w, r, taskID)
	case action == "raw" && r.Method == http.MethodGet:
		s.handleAssistantRawResult(w, r, taskID)
	case action == taskActionWaive && r.Method == http.MethodPost:
		s.handleWaiveTask(w, r, taskID)
	case action == taskActionPause && r.Method == http.MethodPost,
		action == taskActionContinue && r.Method == http.MethodPost,
		action == taskActionCancel && r.Method == http.MethodPost:
		// Dispatch by name: a method value on a nil interface panics before the nil check, and reader without actions is valid.
		s.handleAssistantTaskAction(w, r, taskID, action)
	default:
		http.NotFound(w, r)
	}
}

// The actor is never read from the body.
func (s *Server) handleWaiveTask(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.assistantActions == nil {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAttachBodyBytes)).Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorCode(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequestBody)
		return
	}
	if strings.TrimSpace(body.Reason) == "" {
		writeErrorCode(w, http.StatusBadRequest, "reason_required")
		return
	}
	if err := s.assistantActions.WaiveTask(r.Context(), taskID, body.Reason); err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{keyStatus: "ok"})
}

func (s *Server) handleAssistantTaskAction(w http.ResponseWriter, r *http.Request, taskID, action string) {
	if s.assistantActions == nil {
		http.NotFound(w, r)
		return
	}
	var err error
	switch action {
	case taskActionPause:
		err = s.assistantActions.PauseTask(r.Context(), taskID)
	case taskActionContinue:
		err = s.assistantActions.ContinueTask(r.Context(), taskID)
	case taskActionCancel:
		err = s.assistantActions.CancelTask(r.Context(), taskID)
	default:
		// Unreachable today; fail closed for an action added without updating this switch.
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{keyStatus: "ok"})
}

func (s *Server) handleAssistantEvents(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.assistantsReader == nil {
		http.NotFound(w, r)
		return
	}
	cursor, ok := parseUintQuery(r, "cursor")
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	limit := defaultAssistantEventsLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= maxAssistantEventsLimit {
			limit = n
		}
	}
	events, nextCursor, hasMore, err := s.assistantsReader.TaskEvents(taskID, cursor, limit)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"events": events, "next_cursor": nextCursor, "has_more": hasMore,
	})
}
