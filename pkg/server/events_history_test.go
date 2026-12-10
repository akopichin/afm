package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	"github.com/akopichin/afm/contracts/state"
)

// historyReader serves a fixed journal, or fails to read it.
type historyReader struct {
	transitions []state.Transition
	err         error
}

func (h historyReader) Snapshot() state.RunState {
	return state.RunState{Stages: map[string]state.StageState{testStageID: {}}}
}

func (h historyReader) History() ([]state.Transition, error) { return h.transitions, h.err }

func TestEvents_JournalReadFailureIsAServerError(t *testing.T) {
	srv := newTestServer(t, Config{})
	srv.store = historyReader{err: errors.New("events.jsonl: read failed")}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/events", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: %s", w.Code, w.Body.String())
	}
}

// One transition publishes several events with its timestamp, and transitions committed together share one:
// the replay keeps the journal order among them while agent actions around them are sorted in.
func TestEvents_EqualTimestampsKeepTheJournalOrder(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var transitions []state.Transition
	for seq := uint64(1); seq <= 64; seq++ {
		transitions = append(transitions, state.Transition{Seq: seq, StageID: testStageID, Event: eventAskUser, To: state.StatusAwaitingUserInput, Time: at})
	}
	srv := newTestServer(t, Config{})
	srv.store = historyReader{transitions: transitions}
	// Replayed actions are spaced a second apart up to the log's mtime: half land before the transitions, half after.
	const actions = 200
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}` + "\n"
	logPath := filepath.Join(srv.runDir, testStageID, "planning.jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte(strings.Repeat(line, actions)), 0o644); err != nil {
		t.Fatal(err)
	}
	mtime := at.Add(actions / 2 * time.Second).Add(time.Millisecond)
	if err := os.Chtimes(logPath, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	events, err := srv.reconstructEventHistory("")
	if err != nil {
		t.Fatal(err)
	}
	var fromJournal []feedEvent
	for _, e := range events {
		if e.Seq != 0 {
			fromJournal = append(fromJournal, e)
		}
	}
	if len(fromJournal) != 2*len(transitions) || len(events) != len(fromJournal)+actions {
		t.Fatalf("%d journal events of %d, want %d of %d", len(fromJournal), len(events), 2*len(transitions), 2*len(transitions)+actions)
	}
	for i, e := range fromJournal {
		wantType := "stage_status_changed"
		if i%2 == 1 {
			wantType = eventAskUser
		}
		if e.Seq != uint64(i/2+1) || e.Type != wantType {
			t.Fatalf("journal event %d is %s of seq %d, want %s of seq %d", i, e.Type, e.Seq, wantType, i/2+1)
		}
	}
}

// The engine names the reason of a stage whose retries ran out; the feed turns that transition into retry_exhausted.
func TestTransitionToFeedEvents_RetriesExhaustedFollowsTheEngineReason(t *testing.T) {
	failed := func(reason string) state.Transition {
		return state.Transition{Seq: 3, StageID: testStageID, From: state.StatusRunning, To: state.StatusFailed, Event: "fail", Reason: reason}
	}

	exhausted := transitionToFeedEvents(failed(implorchestrator.ReasonRetriesExhausted))
	if len(exhausted) != 2 || exhausted[1].Type != "retry_exhausted" {
		t.Errorf("events of the exhausted fail = %+v, want stage_status_changed then retry_exhausted", exhausted)
	}
	if other := transitionToFeedEvents(failed("agent crashed")); len(other) != 1 {
		t.Errorf("events of another fail = %+v, want only stage_status_changed", other)
	}
}
