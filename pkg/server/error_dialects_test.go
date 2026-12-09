package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akopichin/afm-engine/engine"
	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
)

// refusal is a response with its error body decoded; Code and Message stay empty when the body is not JSON.
type refusal struct {
	Status      int
	ContentType string
	Code        string
	Message     string
	Raw         string
}

// typedAs is sentinel the way the engine's flow and graph groups return it: typed, with the sentinel's text.
func typedAs(kind engine.Kind, code string, sentinel error) error {
	return &engine.Error{Kind: kind, Code: code, Message: sentinel.Error(), Err: sentinel}
}

func failingApproval(err error) *fakeApproval {
	return &fakeApproval{snapshot: func(string) (control.ApprovalSnapshot, error) { return control.ApprovalSnapshot{}, err }}
}

// localGet is a GET the approval route's loopback guard admits.
func localGet(path string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "127.0.0.1:8080"
	return req
}

func serve(t *testing.T, srv *Server, req *http.Request) refusal {
	t.Helper()
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	r := refusal{Status: w.Code, ContentType: w.Header().Get("Content-Type"), Raw: w.Body.String()}
	var body struct{ Error, Message string }
	if json.Unmarshal(w.Body.Bytes(), &body) == nil {
		r.Code, r.Message = body.Error, body.Message
	}
	return r
}

// A finalizing run refuses a change the same way whichever group of the engine the route reaches.
func TestErrors_AFinalizingRunIsUnavailableOnEveryRoute(t *testing.T) {
	rejected := &state.OperationRejectedError{Code: assistants.CodeRunFinalizing, Reason: "the run is finalizing"}
	srv := newTestServer(t, Config{
		FlowActions:      &fakeFlowActions{pauseErr: typedAs(engine.KindClosed, engine.CodeRunFinalizing, implorchestrator.ErrRunFinalizing)},
		GraphActions:     &fakeGraphActions{previewErr: rejected},
		AssistantActions: &fakeAssistantActions{attachErr: rejected},
	})
	for name, req := range map[string]*http.Request{
		"flow pause":    httptest.NewRequest(http.MethodPost, "/api/flow/pause", nil),
		"graph preview": httptest.NewRequest(http.MethodPost, "/api/run/graph/preview", bytes.NewReader(addStageBody("append", "n", "claude", nil))),
		"attach":        httptest.NewRequest(http.MethodPost, "/api/stages/"+testStageID+"/assistants", bytes.NewReader(attachBody("req-1", "reviewer"))),
	} {
		if got := serve(t, srv, req); got.Status != http.StatusServiceUnavailable || got.Code != "run_finalizing" {
			t.Errorf("%s: %d %q, want 503 run_finalizing", name, got.Status, got.Raw)
		}
	}
}

// Every refusal of a stage route is JSON with a code, whether or not the engine named one.
func TestErrors_EveryStageRouteRefusalIsJSON(t *testing.T) {
	for name, err := range map[string]error{
		"engine error without a code": &engine.Error{Kind: engine.KindNotFound, Message: "no plan is waiting"},
		"engine error with a code":    &engine.Error{Kind: engine.KindConflict, Code: engine.CodeFlowPaused, Message: "flow is paused"},
	} {
		srv := newTestServer(t, Config{Approval: failingApproval(err)})
		got := serve(t, srv, localGet("/api/stages/"+testStageID+"/approval"))
		if got.ContentType != "application/json" || got.Code == "" {
			t.Errorf("%s: %d %s %q, want a JSON body with a code", name, got.Status, got.ContentType, got.Raw)
		}
	}
	srv := newTestServer(t, Config{})
	got := serve(t, srv, httptest.NewRequest(http.MethodPost, "/api/stages/a$b/approve", nil))
	if got.Status != http.StatusBadRequest || got.ContentType != "application/json" || got.Code != "invalid_stage_id" {
		t.Errorf("invalid stage id: %d %s %q, want 400 invalid_stage_id", got.Status, got.ContentType, got.Raw)
	}
}

// An unexpected failure is a 500 whose text stays in the log: it can name paths and other internals.
func TestErrors_AnUnexpectedFailureKeepsItsTextOutOfTheResponse(t *testing.T) {
	leak := errors.New("open /home/user/.afm/secret: boom")
	srv := newTestServer(t, Config{
		FlowActions: &fakeFlowActions{pauseErr: leak},
		Approval:    failingApproval(leak),
	})
	for name, req := range map[string]*http.Request{
		"approval": localGet("/api/stages/" + testStageID + "/approval"),
		"flow":     httptest.NewRequest(http.MethodPost, "/api/flow/pause", nil),
	} {
		got := serve(t, srv, req)
		if got.Status != http.StatusInternalServerError || got.Code != errCodeInternal || strings.Contains(got.Raw, "/home/user") {
			t.Errorf("%s: %d %q, want 500 internal without the error text", name, got.Status, got.Raw)
		}
	}
}
