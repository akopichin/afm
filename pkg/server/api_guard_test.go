package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/gorilla/websocket"
)

const foreignOrigin = "http://evil.example"

// postFromForeignOrigin posts body as a page on another site would.
func postFromForeignOrigin(t *testing.T, srv *Server, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Origin", foreignOrigin)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// Any web page the user has open can send a simple POST to the loopback API without a preflight; the server must
// refuse it before a handler runs, on the routes that check nothing themselves.
func TestAPIGuard_RefusesForeignOriginOnStageAndFlowMutations(t *testing.T) {
	srv, _ := setupTestServer(t)
	flow := &fakeFlowActions{reviewState: reviewStatePaused}
	srv.flowActions, srv.reviewState = flow, flow.review
	stage := "/api/stages/" + testStageID
	routes := []struct{ method, path, body string }{
		{http.MethodPost, stage + "/approve", ""},
		{http.MethodPost, stage + "/revise", `{"feedback":"x"}`},
		{http.MethodPost, stage + "/note", `{"note":"x"}`},
		{http.MethodPost, stage + "/button", `{"name":"x"}`},
		{http.MethodPost, stage + "/retry", ""},
		{http.MethodPost, stage + "/pause", ""},
		{http.MethodPost, stage + "/continue", ""},
		{http.MethodPost, "/api/usage-limit/reset", `{"provider":"claude"}`},
		{http.MethodPost, stage + "/retry-hook", ""},
		{http.MethodPost, stage + "/skip-hook", ""},
		{http.MethodPost, stage + "/dialog/answer", `{"id":"q1","answer":"x"}`},
		{http.MethodPost, stage + "/dialog/cancel", ""},
		{http.MethodPost, "/api/flow/pause", ""},
		{http.MethodPost, "/api/flow/notes", `{"text":"x"}`},
		{http.MethodPut, "/api/flow/notes/n1", `{"text":"x"}`},
		{http.MethodDelete, "/api/flow/notes/n1?expected_rev=1", ""},
		{http.MethodPost, "/api/flow/notes/inject", `{"stage_id":"s1"}`},
		{http.MethodPost, "/api/flow/notes/cancel", ""},
	}
	for _, route := range routes {
		for _, origin := range []string{foreignOrigin, "null", "http://127.0.0.1:1"} {
			req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "text/plain")
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, req)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"forbidden_origin"`) {
				t.Errorf("%s %s with Origin %q: HTTP %d %s, want 403 forbidden_origin", route.method, route.path, origin, w.Code, w.Body)
			}
		}
	}
}

// Non-browser clients (agents, the SDK, Desktop's main process) send no Origin, and the dashboard sends its own;
// both keep working, and a foreign page may still read through GET, which CORS keeps it from seeing.
func TestAPIGuard_AdmitsRequestsWithoutOriginOrFromTheSameOrigin(t *testing.T) {
	srv, _ := setupTestServer(t)
	var feedbacks []string
	srv.useFakes(fakeStageActions{revise: func(_ context.Context, _, feedback string) (bool, uint64, error) {
		feedbacks = append(feedbacks, feedback)
		return true, 1, nil
	}}, nil)
	for _, origin := range []string{"", "http://example.com"} {
		req := httptest.NewRequest(http.MethodPost, "/api/stages/"+testStageID+"/revise", strings.NewReader(`{"feedback":"fix it"}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("revise with Origin %q: HTTP %d %s, want 200", origin, w.Code, w.Body)
		}
	}
	if len(feedbacks) != 2 {
		t.Fatalf("Revise ran %d times, want 2", len(feedbacks))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Origin", foreignOrigin)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/status with a foreign Origin: HTTP %d, want 200", w.Code)
	}
}

// A foreign page must not read the run's event stream: WebSocket handshakes are not subject to CORS.
func TestAPIGuard_RefusesForeignOriginOnTheWebSocket(t *testing.T) {
	srv, _ := setupTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {foreignOrigin}})
	if err == nil {
		_ = conn.Close()
		t.Fatal("a foreign Origin opened the event stream")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Origin handshake: %v, want 403", resp)
	}
	_ = resp.Body.Close()

	for _, header := range []http.Header{nil, {"Origin": {ts.URL}}} {
		conn, resp, err := websocket.DefaultDialer.Dial(wsURL, header)
		if err != nil {
			t.Fatalf("handshake with %v: %v", header, err)
		}
		_ = resp.Body.Close()
		_ = conn.Close()
	}
}

// A multi-megabyte feedback must not be buffered and written to the journal.
func TestAPIGuard_CapsRequestBodies(t *testing.T) {
	srv, _ := setupTestServer(t)
	reached := 0
	srv.useFakes(fakeStageActions{revise: func(context.Context, string, string) (bool, uint64, error) {
		reached++
		return true, 1, nil
	}}, nil)
	big := `{"feedback":"` + strings.Repeat("x", 2<<20) + `"}`
	path := "/api/stages/" + testStageID + "/revise"

	declared := httptest.NewRequest(http.MethodPost, path, strings.NewReader(big))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, declared)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared oversized body: HTTP %d, want 413", w.Code)
	}

	streamed := httptest.NewRequest(http.MethodPost, path, io.MultiReader(strings.NewReader(big)))
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, streamed)
	if w.Code == http.StatusOK {
		t.Errorf("streamed oversized body: HTTP %d, want a refusal", w.Code)
	}
	if reached != 0 {
		t.Fatalf("an oversized feedback reached Revise %d times", reached)
	}
}

// The attachment upload keeps its own, larger limit: a pasted screenshot is bigger than a command.
func TestAPIGuard_AttachmentUploadKeepsItsLargerLimit(t *testing.T) {
	srv, _ := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/stages/"+testStageID+"/attachments", bytes.NewReader(make([]byte, 2<<20)))
	req.Header.Set("Content-Type", mimePNG)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("2 MiB attachment: HTTP %d %s, want 200", w.Code, w.Body)
	}
}

// The dashboard sends no data frames; a client streaming a huge one must lose the connection, not be read forever.
func TestWebSocket_DropsAClientThatSendsAnOversizedFrame(t *testing.T) {
	srv, _ := setupTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = conn.Close() }()
	waitForCondition(t, func() bool { return srv.ConnectedClients() == 1 })

	_ = conn.WriteMessage(websocket.TextMessage, bytes.Repeat([]byte("x"), 1<<20))

	waitForCondition(t, func() bool { return srv.ConnectedClients() == 0 })
}

// When the writer gives up on a client (here: the event queue overflowed), the connection ends at once instead of
// waiting for the client's pong deadline, so the dashboard hold at exit does not count it.
func TestWebSocket_WriterExitEndsTheConnection(t *testing.T) {
	events := &pushedEvents{events: make(chan bus.Event), unsubscribed: make(chan struct{}), dropped: 11}
	srv := New(Config{RedactSecrets: testenv.RedactSecrets, UIBus: events})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = conn.Close() }()

	events.events <- bus.Event{Type: "test"}

	waitForCondition(t, func() bool { return srv.ConnectedClients() == 0 })
}
