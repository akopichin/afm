package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/akopichin/afm/contracts/agentcomm"
	orchestrator "github.com/akopichin/afm/contracts/control"
)

// /api/mesh/* is the dashboard adapter: the actor is always the human operator, never read from a request.

// nil means the capability is off: every route 404s.
type MeshActions interface {
	ListParticipants(ctx context.Context) ([]agentcomm.Participant, error)
	Threads(ctx context.Context) (orchestrator.ThreadPage, error)
	OpenThread(ctx context.Context, requestID string, req MeshOpenThreadRequest) (agentcomm.Thread, error)
	CloseThread(ctx context.Context, requestID, threadID string) error
	UpdateThreadTitle(ctx context.Context, requestID, threadID string, req MeshTopicRequest) (orchestrator.UpdateThreadTitleReceipt, error)
	// Without ThreadID the Service picks or opens a conversation with req.Recipients (aliases or ids).
	Send(ctx context.Context, requestID string, req MeshUserSendRequest) (MeshSendReceipt, error)
	Thread(ctx context.Context, threadID string, cursor uint64, limit int) (MeshMessagePage, error)
	Inbox(ctx context.Context, cursor uint64, limit int) (MeshMessagePage, error)
	// In journal order, after cursor.
	StageMessages(ctx context.Context, stageID string, cursor uint64, limit int) (MeshStageMessagePage, error)
	Board(ctx context.Context, key string) ([]agentcomm.BoardEntry, error)
	// req.Notify participants get one message about the entry.
	PublishBoard(ctx context.Context, requestID string, req MeshBoardPublishRequest) (agentcomm.BoardEntry, error)
	AttachAndSend(ctx context.Context, requestID string, req MeshAttachAndSendRequest) (MeshAttachAndSendResult, error)
	// Typed tasks exist only in runs created with the typed protocol.
	BoardTasksEnabled() bool
	// Empty key returns all.
	BoardTasks(ctx context.Context, key string) ([]agentcomm.BoardTaskView, error)
	BoardTask(ctx context.Context, requestID string, req MeshBoardTaskRequest) (orchestrator.BoardTaskReceipt, error)
	Loops(ctx context.Context) (orchestrator.LoopPage, error)
	Loop(ctx context.Context, requestID string, cmd MeshLoopCommand) (orchestrator.LoopView, error)
}

// OwnerWaitActions needs the owner's own credential (Config.OwnerToken), not same-origin trust.
type OwnerWaitActions interface {
	StageWaits(ctx context.Context, stageID string) ([]orchestrator.StageWaitView, error)
	// One operation keyed by requestID; a wait answered first keeps that outcome.
	CancelStageWaits(ctx context.Context, requestID, stageID string, req OwnerCancelWaitsRequest) ([]orchestrator.StageWaitView, error)
}

type OwnerCancelWaitsRequest struct {
	WaitIDs []string `json:"wait_ids"`
	Reason  string   `json:"reason,omitempty"`
}

// The adapter makes sure the human is in the member set.
type MeshOpenThreadRequest struct {
	Title       string   `json:"title"`
	Scope       string   `json:"scope"` // "stage" or "run", required, no default
	Members     []string `json:"member_ids"`
	MaxMessages int      `json:"max_messages,omitempty"`
	// The stage whose feed shows the thread.
	OriginStage string `json:"origin_stage,omitempty"`
}

// The adapter supplies the actor.
type MeshTopicRequest struct {
	Title            string `json:"title"`
	ExpectedTitleSeq uint64 `json:"expected_title_seq"`
}

// OriginStage: the stage feed the message is written from.
type MeshUserSendRequest struct {
	MeshSendRequest
	OriginStage string `json:"origin_stage,omitempty"`
}

// Threads carries those opened or closed after the cursor; a client merges them by id, so status arrives alone.
type MeshStageMessagePage struct {
	Messages           []agentcomm.Message          `json:"messages"`
	Threads            []agentcomm.Thread           `json:"threads"`
	NextCursor         uint64                       `json:"next_cursor"`
	HasMore            bool                         `json:"has_more"`
	SideAgentFailedIDs map[agentcomm.MessageID]bool `json:"-"`
}

// No author field: a key is revised only by its own author. Each of Notify gets one message.
type MeshBoardPublishRequest struct {
	MeshPublishRequest
	Notify []string `json:"notify,omitempty"`
}

// No command/model/executor field, so the client cannot supply one. Omit StageID with Scope "run" for a run agent.
type MeshAttachAndSendRequest struct {
	ProfileID    string   `json:"profile_id"`
	Scope        string   `json:"scope,omitempty"`
	StageID      string   `json:"stage_id,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	Title        string   `json:"title,omitempty"`
	Instruction  string   `json:"instruction,omitempty"`
	FirstMessage *string  `json:"first_message,omitempty"`
	Recipients   []string `json:"recipient_ids,omitempty"`
	// For a run agent: the stage whose feed it was added from.
	OriginStage string `json:"origin_stage,omitempty"`
}

type MeshAttachAndSendResult struct {
	TaskID        string  `json:"task_id"`
	ParticipantID string  `json:"participant_id"`
	ThreadID      string  `json:"thread_id"`
	MessageID     *string `json:"message_id,omitempty"`
	// Lets the dashboard show the participant before its next roster poll.
	Participant *agentcomm.Participant `json:"participant,omitempty"`
}

const (
	meshSegParticipants   = "participants"
	meshSegBoard          = "board"
	meshSegTasks          = "tasks"
	meshSegInbox          = "inbox"
	meshSegThreads        = "threads"
	meshSegAttachAndSend  = "attach-and-send"
	meshSegThreadMessages = "messages"
	meshSegThreadClose    = "close"
	meshSegThreadTopic    = "topic"
	meshSegStages         = "stages"
	meshSegWaits          = "waits"
	meshSegWaitsCancel    = "cancel"
	meshSegLoops          = "loops"
	meshSegLoop           = "loop"
)

func (s *Server) routeMesh(w http.ResponseWriter, r *http.Request) {
	if s.mesh == nil {
		http.NotFound(w, r)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/mesh/")
	segs := strings.Split(path, "/")

	switch {
	case path == meshSegParticipants && r.Method == http.MethodGet:
		s.handleMeshParticipants(w, r)
	case path == meshSegBoard && r.Method == http.MethodGet:
		s.handleMeshBoard(w, r)
	case path == meshSegBoard && r.Method == http.MethodPost:
		s.handleMeshPublishBoard(w, r)
	case path == meshSegTasks && r.Method == http.MethodPost:
		s.handleMeshBoardTask(w, r)
	case path == meshSegLoops && r.Method == http.MethodGet:
		s.handleMeshLoops(w, r)
	case path == meshSegLoop && r.Method == http.MethodPost:
		s.handleMeshLoop(w, r)
	case path == meshSegInbox && r.Method == http.MethodGet:
		s.handleMeshInbox(w, r)
	case path == meshSegThreads && r.Method == http.MethodGet:
		s.handleMeshThreads(w, r)
	case path == meshSegThreads && r.Method == http.MethodPost:
		s.handleMeshOpenThread(w, r)
	case path == meshSegAttachAndSend && r.Method == http.MethodPost:
		s.handleMeshAttachAndSend(w, r)
	case path == meshSegThreadMessages && r.Method == http.MethodPost:
		s.handleMeshSend(w, r, "")
	case len(segs) == 2 && segs[0] == meshSegThreads && segs[1] != "" && r.Method == http.MethodGet:
		s.handleMeshReadThread(w, r, segs[1])
	case len(segs) == 3 && segs[0] == meshSegThreads && segs[1] != "" && segs[2] == meshSegThreadMessages && r.Method == http.MethodPost:
		s.handleMeshSend(w, r, segs[1])
	case len(segs) == 3 && segs[0] == meshSegThreads && segs[1] != "" && segs[2] == meshSegThreadClose && r.Method == http.MethodPost:
		s.handleMeshCloseThread(w, r, segs[1])
	case len(segs) == 3 && segs[0] == meshSegThreads && segs[1] != "" && segs[2] == meshSegThreadTopic && r.Method == http.MethodPost:
		s.handleMeshUpdateThreadTitle(w, r, segs[1])
	case len(segs) == 3 && segs[0] == meshSegStages && segs[2] == meshSegThreadMessages && r.Method == http.MethodGet:
		s.handleMeshStageMessages(w, r, segs[1])
	case len(segs) == 3 && segs[0] == meshSegStages && segs[2] == meshSegWaits && r.Method == http.MethodGet:
		s.handleOwnerListWaits(w, r, segs[1])
	case len(segs) == 4 && segs[0] == meshSegStages && segs[2] == meshSegWaits && segs[3] == meshSegWaitsCancel && r.Method == http.MethodPost:
		s.handleOwnerCancelWaits(w, r, segs[1])
	default:
		http.NotFound(w, r)
	}
}

// Origin, loopback or mesh trust never stand in for the token; without a configured token the routes 404.
func (s *Server) authenticateOwner(w http.ResponseWriter, r *http.Request) bool {
	if s.ownerWaits == nil || s.ownerTokenDigest == nil {
		http.NotFound(w, r)
		return false
	}
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if found && strings.EqualFold(scheme, "Bearer") && token != "" {
		// Comparing digests takes the same time whatever the token length.
		digest := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(digest[:], s.ownerTokenDigest[:]) == 1 {
			w.Header().Set("Cache-Control", "no-store")
			return true
		}
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeErrorCode(w, http.StatusUnauthorized, "unauthorized")
	return false
}

// waits is never null.
func ownerWaitsResponse(stageID string, waits []orchestrator.StageWaitView) map[string]any {
	if waits == nil {
		waits = []orchestrator.StageWaitView{}
	}
	return map[string]any{"stage_id": stageID, "waits": waits}
}

func (s *Server) handleOwnerListWaits(w http.ResponseWriter, r *http.Request, stageID string) {
	if !s.authenticateOwner(w, r) {
		return
	}
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	waits, err := s.ownerWaits.StageWaits(r.Context(), stageID)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, ownerWaitsResponse(stageID, waits))
}

func (s *Server) handleOwnerCancelWaits(w http.ResponseWriter, r *http.Request, stageID string) {
	if !s.authenticateOwner(w, r) {
		return
	}
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	var body struct {
		RequestID string `json:"request_id"`
		OwnerCancelWaitsRequest
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" || len(body.WaitIDs) == 0 {
		writeErrorCode(w, http.StatusBadRequest, "request_id_and_wait_ids_required")
		return
	}
	waits, err := s.ownerWaits.CancelStageWaits(r.Context(), body.RequestID, stageID, body.OwnerCancelWaitsRequest)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, ownerWaitsResponse(stageID, waits))
}

func (s *Server) handleMeshParticipants(w http.ResponseWriter, r *http.Request) {
	participants, err := s.mesh.ListParticipants(r.Context())
	if err != nil {
		s.writeError(w, err)
		return
	}
	hidden := s.hiddenPoints()
	views := make([]meshParticipantView, 0, len(participants))
	for _, p := range participants {
		if p.Kind == agentcomm.KindStageAgent && hidden[p.StageID] {
			continue
		}
		views = append(views, s.meshParticipantView(p))
	}
	writeJSON(w, map[string]any{"participants": views})
}

// The human belongs to every thread of the run.
func (s *Server) handleMeshThreads(w http.ResponseWriter, r *http.Request) {
	page, err := s.mesh.Threads(r.Context())
	if err != nil {
		s.writeError(w, err)
		return
	}
	if page.Threads == nil {
		page.Threads = []agentcomm.Thread{}
	}
	if page.Summaries == nil {
		page.Summaries = map[agentcomm.ThreadID]orchestrator.ThreadSummary{}
	}
	writeJSON(w, page)
}

// With typed tasks, tasks lists all of them whatever the key.
func (s *Server) handleMeshBoard(w http.ResponseWriter, r *http.Request) {
	entries, err := s.mesh.Board(r.Context(), r.URL.Query().Get("key"))
	if err != nil {
		s.writeError(w, err)
		return
	}
	resp := map[string]any{"entries": entries, "typed_tasks": false}
	if s.mesh.BoardTasksEnabled() {
		tasks, err := s.mesh.BoardTasks(r.Context(), "")
		if err != nil {
			s.writeError(w, err)
			return
		}
		resp["typed_tasks"] = true
		resp["tasks"] = boardTasksForClient(tasks)
	}
	writeJSON(w, resp)
}

func (s *Server) handleMeshBoardTask(w http.ResponseWriter, r *http.Request) {
	requestID, req, ok := decodeBoardTaskBody(w, r)
	if !ok {
		return
	}
	receipt, err := s.mesh.BoardTask(r.Context(), requestID, req)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, receipt)
}

func (s *Server) handleMeshLoops(w http.ResponseWriter, r *http.Request) {
	page, err := s.mesh.Loops(r.Context())
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, loopsForClient(page))
}

// origin_stage is the Feed the loop is created from.
func (s *Server) handleMeshLoop(w http.ResponseWriter, r *http.Request) {
	requestID, cmd, ok := decodeLoopBody(w, r)
	if !ok {
		return
	}
	view, err := s.mesh.Loop(r.Context(), requestID, cmd)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, view)
}

func (s *Server) handleMeshInbox(w http.ResponseWriter, r *http.Request) {
	cursor, limit := parseCursorLimit(r)
	page, err := s.mesh.Inbox(r.Context(), cursor, limit)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, page)
}

func (s *Server) handleMeshReadThread(w http.ResponseWriter, r *http.Request, threadID string) {
	if !isValidStageID(threadID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_thread_id")
		return
	}
	cursor, limit := parseCursorLimit(r)
	page, err := s.mesh.Thread(r.Context(), threadID, cursor, limit)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, map[string]any{"messages": meshMessagesForClient(page.Messages, page.SideAgentFailedIDs), "next_cursor": page.NextCursor})
}

// cursor is the seq of the last message read.
func (s *Server) handleMeshStageMessages(w http.ResponseWriter, r *http.Request, stageID string) {
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	cursor, limit := parseCursorLimit(r)
	page, err := s.mesh.StageMessages(r.Context(), stageID, cursor, limit)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, map[string]any{"messages": meshMessagesForClient(page.Messages, page.SideAgentFailedIDs), "threads": page.Threads, "next_cursor": page.NextCursor, "has_more": page.HasMore})
}

// Adds the side failure bit to human reads only; the journal schema is unchanged.
func meshMessagesForClient(messages []agentcomm.Message, failed map[agentcomm.MessageID]bool) []any {
	views := make([]any, 0, len(messages))
	for _, msg := range messages {
		if failed[msg.ID] {
			views = append(views, struct {
				agentcomm.Message
				SideAgentFailed bool `json:"side_agent_failed"`
			}{Message: msg, SideAgentFailed: true})
		} else {
			views = append(views, msg)
		}
	}
	return views
}

// No actor or sender field: the human identity is fixed by the adapter.
func (s *Server) handleMeshOpenThread(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshOpenThreadRequest
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	thread, err := s.mesh.OpenThread(r.Context(), body.RequestID, body.MeshOpenThreadRequest)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, thread)
}

// A path thread id always wins over a body thread_id.
func (s *Server) handleMeshSend(w http.ResponseWriter, r *http.Request, pathThreadID string) {
	if pathThreadID != "" && !isValidStageID(pathThreadID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_thread_id")
		return
	}
	var body struct {
		RequestID string `json:"request_id"`
		MeshUserSendRequest
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	if pathThreadID != "" {
		body.ThreadID = pathThreadID
	}
	if body.ThreadID != "" && !isValidStageID(body.ThreadID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_thread_id")
		return
	}
	if body.OriginStage != "" && !isValidStageID(body.OriginStage) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	receipt, err := s.mesh.Send(r.Context(), body.RequestID, body.MeshUserSendRequest)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, receipt)
}

func (s *Server) handleMeshCloseThread(w http.ResponseWriter, r *http.Request, threadID string) {
	if !isValidStageID(threadID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_thread_id")
		return
	}
	var body struct {
		RequestID string `json:"request_id"`
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	if err := s.mesh.CloseThread(r.Context(), body.RequestID, threadID); err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, map[string]string{keyStatus: "ok"})
}

func (s *Server) handleMeshUpdateThreadTitle(w http.ResponseWriter, r *http.Request, threadID string) {
	if !isValidStageID(threadID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_thread_id")
		return
	}
	var body struct {
		RequestID        string  `json:"request_id"`
		Title            *string `json:"title"`
		ExpectedTitleSeq *uint64 `json:"expected_title_seq"`
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	if body.Title == nil || body.ExpectedTitleSeq == nil {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequestBody)
		return
	}
	receipt, err := s.mesh.UpdateThreadTitle(r.Context(), body.RequestID, threadID, MeshTopicRequest{Title: *body.Title, ExpectedTitleSeq: *body.ExpectedTitleSeq})
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, receipt)
}

func (s *Server) handleMeshPublishBoard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshBoardPublishRequest
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	entry, err := s.mesh.PublishBoard(r.Context(), body.RequestID, body.MeshBoardPublishRequest)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, entry)
}

func (s *Server) handleMeshAttachAndSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"request_id"`
		MeshAttachAndSendRequest
	}
	if !decodeAgentMeshBody(w, r, &body) {
		return
	}
	if body.RequestID == "" {
		writeErrorCode(w, http.StatusBadRequest, "request_id_required")
		return
	}
	result, err := s.mesh.AttachAndSend(r.Context(), body.RequestID, body.MeshAttachAndSendRequest)
	if err != nil {
		s.writeError(w, err)
		return
	}
	// The outer participant field shadows the embedded one in JSON, adding command_name.
	resp := struct {
		MeshAttachAndSendResult
		Participant *meshParticipantView `json:"participant,omitempty"`
	}{MeshAttachAndSendResult: result}
	if result.Participant != nil {
		view := s.meshParticipantView(*result.Participant)
		resp.Participant = &view
	}
	writeJSON(w, resp)
}
