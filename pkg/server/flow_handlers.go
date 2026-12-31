package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const (
	reviewStateNone   = "none"
	reviewStatePaused = "paused"
)

const pathFlowNotes = "/api/flow/notes"

const maxNoteBodyBytes = 128 << 10

func (s *Server) routeFlow(w http.ResponseWriter, r *http.Request) {
	if s.flowActions == nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.URL.Path == "/api/flow/pause" && r.Method == http.MethodPost:
		s.handleFlowPause(w, r)
	case r.URL.Path == "/api/flow/notes/inject" && r.Method == http.MethodPost:
		s.handleFlowInject(w, r)
	case r.URL.Path == "/api/flow/notes/cancel" && r.Method == http.MethodPost:
		s.handleFlowCancel(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/flow/notes"):
		s.routeFlowNotes(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) routeFlowNotes(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == pathFlowNotes && r.Method == http.MethodGet:
		s.handleNotesList(w, r)
	case r.URL.Path == pathFlowNotes && r.Method == http.MethodPost:
		s.handleNotesAdd(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/flow/notes/") && r.Method == http.MethodPut:
		s.handleNotesUpdate(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/flow/notes/") && r.Method == http.MethodDelete:
		s.handleNotesDelete(w, r)
	default:
		http.NotFound(w, r)
	}
}

// No pause gate.
func (s *Server) handleNotesList(w http.ResponseWriter, r *http.Request) {
	notes, err := s.flowActions.ListNotes()
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"rev": notes.Rev, "notes": notes.Notes})
}

func (s *Server) handleNotesAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Root        string `json:"root"`
		Path        string `json:"path"`
		Line        *int   `json:"line"`
		Text        string `json:"text"`
		ContentSHA  string `json:"content_sha"`
		ExpectedRev int    `json:"expected_rev"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNoteBodyBytes)).Decode(&req); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	note, rev, err := s.flowActions.AddNote(req.Root, req.Path, req.Line, req.Text, req.ContentSHA, req.ExpectedRev)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"note": note, "rev": rev})
}

func (s *Server) handleNotesUpdate(w http.ResponseWriter, r *http.Request) {
	id := extractStageID(r.URL.Path, "/api/flow/notes/", "")
	var req struct {
		Text        string `json:"text"`
		ExpectedRev int    `json:"expected_rev"`
	}
	if id == "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNoteBodyBytes)).Decode(&req); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	rev, err := s.flowActions.UpdateNote(id, req.Text, req.ExpectedRev)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"rev": rev})
}

// expected_rev comes from the query: DELETE has no conventional body.
func (s *Server) handleNotesDelete(w http.ResponseWriter, r *http.Request) {
	id := extractStageID(r.URL.Path, "/api/flow/notes/", "")
	if id == "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	expectedRev, err := strconv.Atoi(r.URL.Query().Get("expected_rev"))
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	rev, err := s.flowActions.DeleteNote(id, expectedRev)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"rev": rev})
}

func (s *Server) handleFlowPause(w http.ResponseWriter, r *http.Request) {
	ids, err := s.flowActions.PauseFlow(r.Context())
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"paused_stages": ids})
}

func (s *Server) handleFlowInject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StageID string `json:"stage_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.StageID == "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_body")
		return
	}
	if err := s.flowActions.InjectNotesAndResume(r.Context(), req.StageID); err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "resuming"})
}

func (s *Server) handleFlowCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.flowActions.CancelNotesAndResume(r.Context()); err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "resuming"})
}
