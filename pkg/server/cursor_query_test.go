package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sideagent "github.com/akopichin/afm/contracts/assistant"
)

func TestCursorQueries_RefuseAValueThatIsNotANumber(t *testing.T) {
	srv := newTestServer(t, Config{
		DiscussionService: &fakeDiscussionService{},
		AssistantsReader:  &fakeAssistantsReader{},
		SideAgent:         &fakeSideAgent{subCh: make(chan sideagent.Event)},
	})
	for _, url := range []string{
		"/api/stages/" + testStageID + "/discussion?cursor=abc",
		"/api/stages/" + testStageID + "/discussion?cursor=-1",
		"/api/assistants/t-1/events?cursor=abc",
		"/api/side-agent?after_seq=abc",
		"/api/side-agent/stream?after_seq=abc",
	} {
		// A stream that accepted the cursor would never end on its own.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil).WithContext(ctx))
		cancel()
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_") {
			t.Errorf("GET %s: %d %s, want 400", url, w.Code, w.Body.String())
		}
	}
}

func TestCursorQueries_TreatAnAbsentCursorAsTheStart(t *testing.T) {
	srv := newTestServer(t, Config{DiscussionService: &fakeDiscussionService{}})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/stages/"+testStageID+"/discussion", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s, want 200", w.Code, w.Body.String())
	}
}
