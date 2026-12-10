package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/agentcomm"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
)

// A typed rejection reaches the client as a 4xx with its reason, so an agent (or the dashboard) can tell
// what to fix instead of seeing a bare "500 internal".
func TestWriteError_RejectionCarriesStatusAndReason(t *testing.T) {
	cases := []struct {
		code assistants.ErrorCode
		want int
	}{
		{assistants.CodeNotFound, http.StatusNotFound},
		{assistants.CodeInvalidRequest, http.StatusBadRequest},
		{agentcomm.CodeWaitCycle, http.StatusConflict},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		(&Server{redact: testenv.RedactSecrets}).writeError(w, &state.OperationRejectedError{Code: tc.code, Reason: "unknown thread mt-x"})
		if w.Code != tc.want {
			t.Fatalf("%s: HTTP %d, want %d", tc.code, w.Code, tc.want)
		}
		var body map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if body["error"] != string(tc.code) || body["message"] != "unknown thread mt-x" {
			t.Fatalf("%s: body = %v, want error code + message", tc.code, body)
		}
	}
}

// A rejection wrapped by the storage layer ("reject control record: %w") is still recognized.
func TestWriteError_WrappedRejection(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{redact: testenv.RedactSecrets}).writeError(w, errors.Join(errors.New("reject control record"), &state.OperationRejectedError{Code: assistants.CodeNotFound, Reason: "x"}))
	if w.Code != http.StatusNotFound {
		t.Fatalf("HTTP %d, want 404", w.Code)
	}
}

// Anything unexpected is still a 500, but with a message pointing at the log (where the error is written).
func TestWriteError_UnexpectedIsInternalWithMessage(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{redact: testenv.RedactSecrets}).writeError(w, errors.New("disk on fire"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("HTTP %d, want 500", w.Code)
	}
	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"] != "internal" || body["message"] == "" {
		t.Fatalf("body = %v, want internal + a message", body)
	}
}

// The logged error goes through the run's own redaction (secrets.env values, live mesh tokens), not only
// the secrets in afm's environment.
func TestWriteError_LogUsesTheRunRedaction(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	s := New(Config{RedactSecrets: func(text string) string { return strings.ReplaceAll(text, "from-secrets-env", "[redacted]") }})
	s.writeError(httptest.NewRecorder(), errors.New("failed with from-secrets-env"))
	if strings.Contains(logged.String(), "from-secrets-env") || !strings.Contains(logged.String(), "[redacted]") {
		t.Fatalf("log = %q, want the run's redaction applied", logged.String())
	}
}
