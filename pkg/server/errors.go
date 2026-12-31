package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/agentapi"
)

const (
	errCodeInternal        = "internal"
	codeInvalidRequestBody = "invalid_request_body"
	codeBodyTooLarge       = "body_too_large"
)

// Shared by REST and MCP so both report the same failure alike.
type EngineErrorInfo struct {
	Status  int
	Kind    string
	Code    string
	Message string
}

// An error that is not an *engine.Error is internal.
func ClassifyEngineError(err error) EngineErrorInfo {
	var ce *engine.Error
	if !errors.As(err, &ce) {
		return EngineErrorInfo{Status: http.StatusInternalServerError, Kind: string(engine.KindInternal), Message: err.Error()}
	}
	return EngineErrorInfo{Status: commandErrorStatus(ce.Kind), Kind: string(ce.Kind), Code: ce.Code, Message: ce.Message}
}

func commandErrorStatus(kind engine.Kind) int {
	switch kind {
	case engine.KindInvalid:
		return http.StatusBadRequest
	case engine.KindNotFound:
		return http.StatusNotFound
	case engine.KindConflict:
		return http.StatusConflict
	case engine.KindClosed:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// The text of an unexpected error goes only to the log.
func (s *Server) writeError(w http.ResponseWriter, err error) {
	var ce *engine.Error
	if !errors.As(err, &ce) {
		if agentapi.WriteKnownError(w, err) {
			return
		}
		log.Printf("ERROR: request failed: %q", s.redact(err.Error())) //nolint:gosec // G706: secrets redacted, %q escapes newlines so a value cannot forge log lines
		writeErrorMessage(w, http.StatusInternalServerError, errCodeInternal, "internal error — see the afm log for details")
		return
	}
	code := ce.Code
	if code == "" {
		code = string(ce.Kind)
	}
	writeErrorMessage(w, commandErrorStatus(ce.Kind), code, ce.Message)
}

// message is omitted when empty.
func writeErrorMessage(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"error": code}
	if message != "" {
		body["message"] = message
	}
	_ = json.NewEncoder(w).Encode(body)
}

func writeErrorCode(w http.ResponseWriter, status int, code string) {
	writeErrorMessage(w, status, code, "")
}
