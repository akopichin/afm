package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/agentapi"
)

// Error codes several routes share; errCodeInternal is every unexpected server-side failure.
const (
	errCodeInternal        = "internal"
	codeInvalidRequestBody = "invalid_request_body"
	codeBodyTooLarge       = "body_too_large"
)

// EngineErrorInfo is the transport-neutral form of a failed engine command, shared by REST and MCP so both
// report the same status, kind and code for the same failure.
type EngineErrorInfo struct {
	Status  int
	Kind    string
	Code    string
	Message string
}

// ClassifyEngineError maps a command error to its HTTP status, kind, stable code and message. An error that
// is not an *engine.Error is internal.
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

// writeError renders any failure as the API's one error body: an engine error by its kind, an admission
// rejection with the statuses the agent API shares, anything else as a 500 whose text goes only to the log.
func (s *Server) writeError(w http.ResponseWriter, err error) {
	var ce *engine.Error
	if !errors.As(err, &ce) {
		if agentapi.WriteKnownError(w, err) {
			return
		}
		log.Printf("ERROR: request failed: %q", s.redactSecrets(err.Error())) //nolint:gosec // G706: secrets redacted, %q escapes newlines so a value cannot forge log lines
		writeErrorMessage(w, http.StatusInternalServerError, errCodeInternal, "internal error — see the afm log for details")
		return
	}
	code := ce.Code
	if code == "" {
		code = string(ce.Kind)
	}
	writeErrorMessage(w, commandErrorStatus(ce.Kind), code, ce.Message)
}

// writeErrorMessage writes {"error": code, "message": message}; message is omitted when empty.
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
