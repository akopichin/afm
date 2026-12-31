package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	implstagefiles "github.com/akopichin/afm-engine/engine/inspection/stagefiles"
	stagefiles "github.com/akopichin/afm/contracts/activity"
)

const errCodeInvalidCursor = "invalid_cursor"

// The client never names the file: the run's notices file is chosen server-side.
func (s *Server) handleAssistantActivity(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.assistantsReader == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	query, errCode := parseActivityQuery(r.URL.Query())
	if errCode != "" {
		writeErrorCode(w, http.StatusBadRequest, errCode)
		return
	}
	page, err := s.assistantsReader.TaskActivity(taskID, query)
	if errors.Is(err, implstagefiles.ErrInvalidCursor) {
		writeErrorCode(w, http.StatusBadRequest, errCodeInvalidCursor)
		return
	}
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

// limit defaults to 100, capped at 200; at most one of after/before. Malformed values are refused, not guessed.
func parseActivityQuery(v url.Values) (stagefiles.ActivityQuery, string) {
	q := stagefiles.ActivityQuery{Limit: stagefiles.DefaultActivityLimit}
	limit, ok := optionalUint(v, "limit")
	if !ok || (limit != nil && *limit == 0) {
		return q, "invalid_limit"
	}
	if limit != nil {
		q.Limit = int(min(*limit, stagefiles.MaxActivityLimit))
	}
	var afterOK, beforeOK bool
	q.After, afterOK = optionalUint(v, "after")
	q.Before, beforeOK = optionalUint(v, "before")
	if !afterOK || !beforeOK || (q.After != nil && q.Before != nil) {
		return q, errCodeInvalidCursor
	}
	return q, ""
}

// nil means absent; a repeated or non-decimal value is not ok.
func optionalUint(v url.Values, key string) (n *uint64, ok bool) {
	if !v.Has(key) {
		return nil, true
	}
	if len(v[key]) != 1 {
		return nil, false
	}
	parsed, err := strconv.ParseUint(v.Get(key), 10, 64)
	if err != nil {
		return nil, false
	}
	return &parsed, true
}
