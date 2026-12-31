package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type DiscussionMessageView struct {
	ID              string   `json:"id"`
	AuthorKind      string   `json:"author_kind"`
	AuthorID        string   `json:"author_id,omitempty"`
	Role            string   `json:"role,omitempty"`
	Executor        string   `json:"executor,omitempty"`
	Round           int      `json:"round"`
	ParentMessageID string   `json:"parent_message_id,omitempty"`
	ContextVersion  string   `json:"context_version,omitempty"`
	Evidence        []string `json:"evidence,omitempty"`
	Body            string   `json:"body,omitempty"`
	// Participant ids also addressed with `@`.
	Mentions []string `json:"mentions,omitempty"`
	// The human wants the running stage agent to answer right away.
	Interrupt bool `json:"interrupt,omitempty"`
	// A human post of a finished stage that nobody replied to.
	Unanswered bool `json:"unanswered,omitempty"`
	// An agent's turn result posted as its reply; it woke nobody.
	AutoResult bool      `json:"auto_result,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	// Journal seq, same order as mesh messages; 0 when unknown (an older cache).
	Seq uint64 `json:"seq,omitempty"`
}

type DiscussionPost struct {
	RequestID string
	Body      string
	Mentions  []string
	// No effect for a stage that is not running.
	Interrupt bool
}

// nil means the capability is off: GET and POST answer 404.
type DiscussionService interface {
	// Messages strictly after cursor, in append order.
	Messages(stageID string, cursor uint64, limit int) (messages []DiscussionMessageView, nextCursor uint64, hasMore bool, err error)
	// Never touches the stage FSM.
	PostMessage(ctx context.Context, stageID string, post DiscussionPost) (messageID string, err error)
}

const (
	defaultDiscussionLimit       = 50
	maxDiscussionLimit           = 200
	maxDiscussionMessageBodyByte = 16 << 10
)

func (s *Server) routeStageDiscussion(w http.ResponseWriter, r *http.Request, stageID string) {
	if s.discussionService == nil {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleDiscussionGet(w, r, stageID)
	case http.MethodPost:
		s.handleDiscussionPost(w, r, stageID)
	default:
		writeErrorCode(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}

func (s *Server) handleDiscussionGet(w http.ResponseWriter, r *http.Request, stageID string) {
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	cursor, ok := parseUintQuery(r, "cursor")
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	limit := defaultDiscussionLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= maxDiscussionLimit {
			limit = n
		}
	}
	messages, next, hasMore, err := s.discussionService.Messages(stageID, cursor, limit)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"messages": messages, "next_cursor": next, "has_more": hasMore,
	})
}

func (s *Server) handleDiscussionPost(w http.ResponseWriter, r *http.Request, stageID string) {
	if !isValidStageID(stageID) {
		writeErrorCode(w, http.StatusBadRequest, "invalid_stage_id")
		return
	}
	var body struct {
		RequestID string   `json:"request_id"`
		Body      string   `json:"body"`
		Mentions  []string `json:"mentions"`
		Interrupt bool     `json:"interrupt"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxDiscussionMessageBodyByte)).Decode(&body); err != nil {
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
	if body.Body == "" {
		writeErrorCode(w, http.StatusBadRequest, "body_required")
		return
	}
	id, err := s.discussionService.PostMessage(r.Context(), stageID, DiscussionPost{
		RequestID: body.RequestID, Body: body.Body, Mentions: body.Mentions, Interrupt: body.Interrupt,
	})
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"message_id": id})
}
