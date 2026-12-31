package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/akopichin/afm/contracts/flow"

	"github.com/akopichin/afm/contracts/agentcomm"
	orchestrator "github.com/akopichin/afm/contracts/control"
)

// The bearer token determines the actor; request bodies cannot choose another sender.

// MaxAgentMeshBodyBytes bounds every POST body on this surface.
const MaxAgentMeshBodyBytes = 32 << 10

// AgentMeshActions is the agent-facing Service. nil means off: every route 404s.
type AgentMeshActions interface {
	// ResolveToken returns the participant of a per-invocation bearer token.
	ResolveToken(token string) (participantID string, ok bool)
	ListParticipants(ctx context.Context, actor string) ([]agentcomm.Participant, error)
	Send(ctx context.Context, requestID, actor string, req MeshSendRequest) (MeshSendReceipt, error)
	// Inbox returns messages not handed to actor yet; with all, the whole history.
	Inbox(ctx context.Context, actor string, cursor uint64, limit int, all bool) (MeshMessagePage, error)
	Thread(ctx context.Context, actor, threadID string, cursor uint64, limit int) (MeshMessagePage, error)
	Ack(ctx context.Context, requestID, actor, messageID string) error
	Wait(ctx context.Context, requestID, actor string, req MeshWaitRequest) (MeshWaitReceipt, error)
	// WaitStatus: empty id means every batch; another participant's wait is unknown.
	WaitStatus(ctx context.Context, actor, id string) ([]MeshWaitReceipt, error)
	CancelWait(ctx context.Context, requestID, actor string, req MeshCancelWaitRequest) error
	// Spawn starts a helper of actor's stage; only a stage agent may.
	Spawn(ctx context.Context, requestID, actor string, req MeshSpawnRequest) (MeshSpawnReceipt, error)
	// HelperResult reads a helper of actor's stage, or with messageID one request of an on_message helper.
	HelperResult(ctx context.Context, actor, taskID, messageID string) (MeshHelperResult, error)
	PublishBoard(ctx context.Context, requestID, actor string, req MeshPublishRequest) (agentcomm.BoardEntry, error)
	Board(ctx context.Context, key string) ([]agentcomm.BoardEntry, error)
	// BoardTask makes one change to a typed board task as actor.
	BoardTask(ctx context.Context, requestID, actor string, req MeshBoardTaskRequest) (orchestrator.BoardTaskReceipt, error)
	// BoardTasks returns all typed board tasks, or the one under key.
	BoardTasks(ctx context.Context, key string) ([]agentcomm.BoardTaskView, error)
	// Loops lists actor's loops; Loop adds or stops one.
	Loops(ctx context.Context, actor string) (orchestrator.LoopPage, error)
	Loop(ctx context.Context, requestID, actor string, cmd MeshLoopCommand) (orchestrator.LoopView, error)
}

// MeshSendRequest is the body of /send and /reply; /reply sets Kind "reply" and requires InReplyTo.
type MeshSendRequest struct {
	ThreadID     string   `json:"thread_id"`
	Recipients   []string `json:"recipient_ids"`
	Kind         string   `json:"kind"`
	InReplyTo    string   `json:"in_reply_to,omitempty"`
	Body         string   `json:"body"`
	ArtifactRefs []string `json:"artifact_refs,omitempty"`
}

type MeshSendReceipt struct {
	MessageID string `json:"message_id"`
	Seq       uint64 `json:"seq"`
	// The thread the message went into; a send without --thread continues there.
	ThreadID string `json:"thread_id,omitempty"`
}

type MeshMessagePage struct {
	Messages   []agentcomm.Message `json:"messages"`
	NextCursor uint64              `json:"next_cursor"`
	// UI projection, never a Mesh journal field.
	SideAgentFailedIDs map[agentcomm.MessageID]bool `json:"-"`
}

// MeshWaitRequest is the /wait body; MessageIDs makes a batch wait with one deadline.
type MeshWaitRequest struct {
	Condition        agentcomm.WaitCondition `json:"condition"`
	MessageIDs       []string                `json:"message_ids,omitempty"`
	DeadlineUnix     *int64                  `json:"deadline_unix,omitempty"`
	ContinuationNote string                  `json:"continuation_note,omitempty"`
}

// MeshWaitReceipt has WaitID, or BatchID and Items. AlreadyPending: WaitID is an equivalent pending wait.
type MeshWaitReceipt struct {
	WaitID         string         `json:"wait_id,omitempty"`
	Status         string         `json:"status"`
	BatchID        string         `json:"batch_id,omitempty"`
	Items          []MeshWaitItem `json:"items,omitempty"`
	AlreadyPending bool           `json:"already_pending,omitempty"`
}

// MeshWaitItem is one request of a batch; Reason says why it ended without an answer.
type MeshWaitItem struct {
	MessageID string `json:"message_id"`
	WaitID    string `json:"wait_id"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

// MeshCancelWaitRequest cancels one wait or the pending waits of a batch.
type MeshCancelWaitRequest struct {
	WaitID  string `json:"wait_id,omitempty"`
	BatchID string `json:"batch_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// MeshSpawnRequest is the /spawn body; Trigger is one_shot by default, or on_message.
type MeshSpawnRequest struct {
	ProfileID   string `json:"profile_id"`
	Title       string `json:"title"`
	Instruction string `json:"instruction"`
	Trigger     string `json:"trigger,omitempty"`
}

// MeshSpawnReceipt: MessageID is the request to wait for; an on_message helper has none.
type MeshSpawnReceipt struct {
	TaskID        string `json:"task_id"`
	ParticipantID string `json:"participant_id"`
	MessageID     string `json:"message_id,omitempty"`
}

// MeshHelperResult: Result is absent while running or ended without one; Request only with message_id.
type MeshHelperResult struct {
	TaskID       string             `json:"task_id"`
	Title        string             `json:"title"`
	Status       string             `json:"status"`
	StatusReason string             `json:"status_reason,omitempty"`
	Generation   uint64             `json:"generation,omitempty"`
	Request      *MeshHelperRequest `json:"request,omitempty"`
	Result       json.RawMessage    `json:"result,omitempty"`
}

// MeshHelperRequest is one on_message request: pending, active, result or failed.
type MeshHelperRequest struct {
	MessageID string `json:"message_id"`
	State     string `json:"state"`
	Turn      uint64 `json:"turn,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// MeshHelperResultOf is the wire form of an orchestrator result view.
func MeshHelperResultOf(view orchestrator.HelperResultView) MeshHelperResult {
	out := MeshHelperResult{
		TaskID: string(view.TaskID), Title: view.Title, Status: string(view.Status), StatusReason: view.StatusReason,
		Generation: view.Generation, Result: view.Result,
	}
	if r := view.Request; r != nil {
		out.Request = &MeshHelperRequest{MessageID: string(r.ID), State: string(r.State), Turn: r.Turn, Reason: r.Reason}
	}
	return out
}

type MeshPublishRequest struct {
	Key             string   `json:"key"`
	Status          string   `json:"status"`
	ArtifactRefs    []string `json:"artifact_refs,omitempty"`
	ExpectedVersion int      `json:"expected_version"`
}

// Pointers tell omitted from cleared; the authenticated caller is the actor.
type MeshBoardTaskRequest struct {
	Action          string    `json:"action"`
	Key             string    `json:"key"`
	ExpectedVersion int       `json:"expected_version"`
	AssignmentID    string    `json:"assignment_id,omitempty"`
	To              string    `json:"to,omitempty"`
	Title           *string   `json:"title,omitempty"`
	Description     *string   `json:"description,omitempty"`
	Coordinator     *string   `json:"coordinator,omitempty"`
	Text            string    `json:"text,omitempty"`
	ArtifactRefs    *[]string `json:"artifact_refs,omitempty"`
}

// DecodeBoardTaskBody reads a board task change; when ok is false it has already responded.
func DecodeBoardTaskBody(w http.ResponseWriter, r *http.Request) (requestID string, req MeshBoardTaskRequest, ok bool) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshBoardTaskRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return "", MeshBoardTaskRequest{}, false
	}
	if body.RequestID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_required")
		return "", MeshBoardTaskRequest{}, false
	}
	return body.RequestID, body.MeshBoardTaskRequest, true
}

const (
	MeshLoopAdd  = "add"
	MeshLoopStop = "stop"
)

// MeshLoopCommand is the loop body shared by dashboard and agent; the adapter supplies the caller.
type MeshLoopCommand struct {
	Action      string
	Target      string
	Every       time.Duration
	Prompt      string
	UntilStage  string
	OriginStage string
	LoopID      string
}

// DecodeLoopBody reads a loop change; when ok is false it has already responded.
func DecodeLoopBody(w http.ResponseWriter, r *http.Request) (requestID string, cmd MeshLoopCommand, ok bool) {
	var body struct {
		RequestID   string `json:"request_id"`
		Action      string `json:"action"`
		Target      string `json:"target"`
		Every       string `json:"every"`
		Prompt      string `json:"prompt"`
		UntilStage  string `json:"until_stage"`
		OriginStage string `json:"origin_stage"`
		LoopID      string `json:"loop_id"`
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return "", MeshLoopCommand{}, false
	}
	reject := func(code string) (string, MeshLoopCommand, bool) {
		WriteErrorCode(w, http.StatusBadRequest, code)
		return "", MeshLoopCommand{}, false
	}
	switch {
	case body.RequestID == "":
		return reject("request_id_required")
	case body.UntilStage != "" && !flow.StageIDSafe(body.UntilStage), body.OriginStage != "" && !flow.StageIDSafe(body.OriginStage):
		return reject("invalid_stage_id")
	}
	cmd = MeshLoopCommand{
		Action: body.Action, Target: body.Target, Prompt: body.Prompt,
		UntilStage: body.UntilStage, OriginStage: body.OriginStage, LoopID: body.LoopID,
	}
	switch body.Action {
	case MeshLoopAdd:
		every, err := time.ParseDuration(body.Every)
		if err != nil {
			return reject("invalid_every")
		}
		cmd.Every = every
	case MeshLoopStop:
		if body.LoopID == "" {
			return reject("loop_id_required")
		}
	default:
		return reject("invalid_action")
	}
	return body.RequestID, cmd, true
}

// LoopsForClient shows no loops as [], never null.
func LoopsForClient(page orchestrator.LoopPage) orchestrator.LoopPage {
	if page.Loops == nil {
		page.Loops = []orchestrator.LoopView{}
	}
	return page
}

// BoardTasksForClient replaces null arrays with empty ones.
func BoardTasksForClient(tasks []agentcomm.BoardTaskView) []agentcomm.BoardTaskView {
	out := make([]agentcomm.BoardTaskView, len(tasks))
	for i, t := range tasks {
		if t.Assignments == nil {
			t.Assignments = []agentcomm.BoardTaskAssignment{}
		}
		out[i] = t
	}
	return out
}

// 401 before touching the Service.
func (s *Handler) authenticateAgentMesh(w http.ResponseWriter, r *http.Request) (actor string, ok bool) {
	token := BearerToken(r)
	if token == "" {
		WriteErrorCode(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	participant, known := s.agentMesh.ResolveToken(token)
	if !known {
		WriteErrorCode(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	return participant, true
}

// BearerToken is the request's bearer token, "" when there is none.
func BearerToken(r *http.Request) string {
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found {
		return ""
	}
	return token
}

// WithMeshToken keeps the token: the actor alone cannot tell two invocations of a stage apart.
func WithMeshToken(ctx context.Context, token string) context.Context {
	return orchestrator.WithMeshInvocation(ctx, token)
}

// Agent requests use bearer tokens and need no Origin header.
const AgentMeshActionReply = "reply"

func (s *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.agentMesh == nil {
		http.NotFound(w, r)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/agent-mesh/")
	if action == "" || strings.Contains(action, "/") {
		http.NotFound(w, r)
		return
	}
	actor, ok := s.authenticateAgentMesh(w, r)
	if !ok {
		return
	}

	switch {
	case action == "whoami" && r.Method == http.MethodGet:
		WriteJSON(w, map[string]string{"participant_id": actor})
	case action == "participants" && r.Method == http.MethodGet:
		s.handleAgentMeshParticipants(w, r, actor)
	case action == "inbox" && r.Method == http.MethodGet:
		s.handleAgentMeshInbox(w, r, actor)
	case action == "thread" && r.Method == http.MethodGet:
		s.handleAgentMeshThread(w, r, actor)
	case action == "board" && r.Method == http.MethodGet:
		s.handleAgentMeshBoard(w, r)
	case action == "wait-status" && r.Method == http.MethodGet:
		s.handleAgentMeshWaitStatus(w, r, actor)
	case action == "helper" && r.Method == http.MethodGet:
		s.handleAgentMeshHelperResult(w, r, actor)
	case action == "tasks" && r.Method == http.MethodGet:
		s.handleAgentMeshBoardTasks(w, r)
	case action == "task" && r.Method == http.MethodPost:
		s.handleAgentMeshBoardTask(w, r, actor)
	case action == "loops" && r.Method == http.MethodGet:
		s.handleAgentMeshLoops(w, r, actor)
	case action == "loop" && r.Method == http.MethodPost:
		s.handleAgentMeshLoop(w, r, actor)
	case action == "send" && r.Method == http.MethodPost:
		s.handleAgentMeshSend(w, r, actor, "")
	case action == AgentMeshActionReply && r.Method == http.MethodPost:
		s.handleAgentMeshSend(w, r, actor, string(agentcomm.MessageKindReply))
	case action == "ack" && r.Method == http.MethodPost:
		s.handleAgentMeshAck(w, r, actor)
	case action == "wait" && r.Method == http.MethodPost:
		s.handleAgentMeshWait(w, r, actor)
	case action == "spawn" && r.Method == http.MethodPost:
		s.handleAgentMeshSpawn(w, r, actor)
	case action == "cancel-wait" && r.Method == http.MethodPost:
		s.handleAgentMeshCancelWait(w, r, actor)
	case action == "publish" && r.Method == http.MethodPost:
		s.handleAgentMeshPublish(w, r, actor)
	default:
		http.NotFound(w, r)
	}
}

func DecodeAgentMeshBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentMeshBodyBytes)).Decode(v); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteErrorCode(w, http.StatusRequestEntityTooLarge, "request_too_large")
		} else {
			WriteErrorCode(w, http.StatusBadRequest, "invalid_request_body")
		}
		return false
	}
	return true
}

func ParseCursorLimit(r *http.Request) (cursor uint64, limit int) {
	cursor, _ = strconv.ParseUint(r.URL.Query().Get("cursor"), 10, 64)
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	return cursor, limit
}

func (s *Handler) handleAgentMeshParticipants(w http.ResponseWriter, r *http.Request, actor string) {
	participants, err := s.agentMesh.ListParticipants(r.Context(), actor)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, map[string]any{"participants": participants})
}

func (s *Handler) handleAgentMeshInbox(w http.ResponseWriter, r *http.Request, actor string) {
	cursor, limit := ParseCursorLimit(r)
	all := r.URL.Query().Get("all") == "1"
	page, err := s.agentMesh.Inbox(r.Context(), actor, cursor, limit, all)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, page)
}

func (s *Handler) handleAgentMeshThread(w http.ResponseWriter, r *http.Request, actor string) {
	threadID := r.URL.Query().Get("id")
	if threadID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "thread_id_required")
		return
	}
	cursor, limit := ParseCursorLimit(r)
	page, err := s.agentMesh.Thread(r.Context(), actor, threadID, cursor, limit)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, page)
}

func (s *Handler) handleAgentMeshBoard(w http.ResponseWriter, r *http.Request) {
	entries, err := s.agentMesh.Board(r.Context(), r.URL.Query().Get("key"))
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, map[string]any{"entries": entries})
}

func (s *Handler) handleAgentMeshBoardTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.agentMesh.BoardTasks(r.Context(), r.URL.Query().Get("key"))
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, map[string]any{"tasks": BoardTasksForClient(tasks)})
}

func (s *Handler) handleAgentMeshBoardTask(w http.ResponseWriter, r *http.Request, actor string) {
	requestID, req, ok := DecodeBoardTaskBody(w, r)
	if !ok {
		return
	}
	receipt, err := s.agentMesh.BoardTask(r.Context(), requestID, actor, req)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, receipt)
}

func (s *Handler) handleAgentMeshLoops(w http.ResponseWriter, r *http.Request, actor string) {
	page, err := s.agentMesh.Loops(r.Context(), actor)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, LoopsForClient(page))
}

// The agent's Feed comes from its identity, so a body origin_stage is dropped, not trusted.
func (s *Handler) handleAgentMeshLoop(w http.ResponseWriter, r *http.Request, actor string) {
	requestID, cmd, ok := DecodeLoopBody(w, r)
	if !ok {
		return
	}
	cmd.OriginStage = ""
	view, err := s.agentMesh.Loop(r.Context(), requestID, actor, cmd)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, view)
}

func (s *Handler) handleAgentMeshSend(w http.ResponseWriter, r *http.Request, actor, forcedKind string) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshSendRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	if forcedKind != "" {
		body.Kind = forcedKind
	}
	receipt, err := s.agentMesh.Send(r.Context(), body.RequestID, actor, body.MeshSendRequest)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, receipt)
}

func (s *Handler) handleAgentMeshAck(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		RequestID string `json:"request_id"`
		MessageID string `json:"message_id"`
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" || body.MessageID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_and_message_id_required")
		return
	}
	if err := s.agentMesh.Ack(r.Context(), body.RequestID, actor, body.MessageID); err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, map[string]string{"status": "ok"})
}

func (s *Handler) handleAgentMeshWait(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshWaitRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	receipt, err := s.agentMesh.Wait(WithMeshToken(r.Context(), BearerToken(r)), body.RequestID, actor, body.MeshWaitRequest)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, receipt)
}

func (s *Handler) handleAgentMeshWaitStatus(w http.ResponseWriter, r *http.Request, actor string) {
	batches, err := s.agentMesh.WaitStatus(r.Context(), actor, r.URL.Query().Get("wait_id"))
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if batches == nil {
		batches = []MeshWaitReceipt{}
	}
	WriteJSON(w, map[string]any{"batches": batches})
}

func (s *Handler) handleAgentMeshSpawn(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshSpawnRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" || body.ProfileID == "" || body.Title == "" || body.Instruction == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_profile_id_title_and_instruction_required")
		return
	}
	receipt, err := s.agentMesh.Spawn(r.Context(), body.RequestID, actor, body.MeshSpawnRequest)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, receipt)
}

func (s *Handler) handleAgentMeshHelperResult(w http.ResponseWriter, r *http.Request, actor string) {
	taskID := r.URL.Query().Get("task_id")
	if taskID == "" {
		WriteErrorCode(w, http.StatusBadRequest, "task_id_required")
		return
	}
	result, err := s.agentMesh.HelperResult(r.Context(), actor, taskID, r.URL.Query().Get("message_id"))
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, result)
}

func (s *Handler) handleAgentMeshCancelWait(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshCancelWaitRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" || (body.WaitID == "") == (body.BatchID == "") {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_and_exactly_one_of_wait_id_or_batch_id_required")
		return
	}
	if err := s.agentMesh.CancelWait(r.Context(), body.RequestID, actor, body.MeshCancelWaitRequest); err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, map[string]string{"status": "ok"})
}

func (s *Handler) handleAgentMeshPublish(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshPublishRequest
	}
	if !DecodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" || body.Key == "" {
		WriteErrorCode(w, http.StatusBadRequest, "request_id_and_key_required")
		return
	}
	entry, err := s.agentMesh.PublishBoard(r.Context(), body.RequestID, actor, body.MeshPublishRequest)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	WriteJSON(w, entry)
}

func WriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

type Handler struct {
	agentMesh AgentMeshActions
	onError   func(http.ResponseWriter, error)
}

func New(actions AgentMeshActions, onError func(http.ResponseWriter, error)) *Handler {
	return &Handler{actions, onError}
}
func (s *Handler) writeAssistantError(w http.ResponseWriter, err error) {
	if s.onError != nil {
		s.onError(w, err)
		return
	}
	if !WriteKnownError(w, err) {
		WriteErrorCode(w, http.StatusInternalServerError, "internal")
	}
}
func WriteErrorCode(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
