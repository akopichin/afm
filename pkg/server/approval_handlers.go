package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/internal/planapproval"
)

// approvalRequest is the strict body of POST /api/stages/{id}/approval; the stage comes from the URL.
type approvalRequest struct {
	RunID            string                   `json:"run_id"`
	ExpectedRevision control.ApprovalRevision `json:"expected_revision"`
}

// routeApproval serves the conditional approval of one stage behind the local guard. Without ApprovalActions
// the route answers 404 like every other capability that is off.
func (s *Server) routeApproval(w http.ResponseWriter, r *http.Request) {
	if s.approval == nil {
		http.NotFound(w, r)
		return
	}
	LocalGuard(http.HandlerFunc(s.handleApproval)).ServeHTTP(w, r)
}

func (s *Server) handleApproval(w http.ResponseWriter, r *http.Request) {
	stageID, ok := stageCommandID(w, r, "/approval")
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		snap, err := s.approval.ApprovalSnapshot(r.Context(), stageID)
		if err != nil {
			s.writeError(w, err)
			return
		}
		// JSON would replace invalid bytes, so the client would approve a revision of text it never saw.
		if !utf8.ValidString(snap.PlanMarkdown) {
			s.writeError(w, planapproval.Conflict(control.CodeApprovalUnavailable, "plan is not valid UTF-8"))
			return
		}
		writeJSON(w, snap)
		return
	}
	req, ok := decodeApprovalRequest(w, r)
	if !ok {
		return
	}
	// Another run's state is meaningless here, so this rejection reads nothing from the engine.
	if runID := s.runID(); runID != "" && req.RunID != runID {
		s.writeError(w, planapproval.Conflict(control.CodeApprovalRunChanged, "run_id does not match the run served here"))
		return
	}
	approve := control.ApproveExpectedRequest{RunID: req.RunID, StageID: stageID, ExpectedRevision: req.ExpectedRevision}
	if _, err := planapproval.Preflight(r.Context(), s.approval, approve); err != nil {
		s.writeError(w, err)
		return
	}
	res, err := s.approval.ApproveExpected(r.Context(), approve)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, res)
}

// ApprovalPreflight keeps the exported entry point for Go clients; the rule lives in planapproval.
func ApprovalPreflight(ctx context.Context, approval ApprovalActions, req control.ApproveExpectedRequest) (control.ApprovalSnapshot, error) {
	return planapproval.Preflight(ctx, approval, req)
}

// decodeApprovalRequest rejects an empty body, unknown fields, trailing data and empty identifiers: a
// conditional approve with a missing revision must never fall back to approving whatever is waiting.
func decodeApprovalRequest(w http.ResponseWriter, r *http.Request) (approvalRequest, bool) {
	var req approvalRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("trailing data")
	}
	if err != nil || req.RunID == "" || req.ExpectedRevision == "" {
		writeErrorMessage(w, http.StatusBadRequest, codeInvalidRequestBody, "run_id and expected_revision are required")
		return approvalRequest{}, false
	}
	return req, true
}
