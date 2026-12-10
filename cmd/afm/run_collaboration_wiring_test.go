package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/assistants"
	orchestrator "github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/server"
)

// capabilitiesOf is the collaboration part of engine.Run.Capabilities for a setup a test resolved itself.
func capabilitiesOf(collab *engine.Collaboration) engine.Capabilities {
	return engine.Capabilities{Collaboration: collab.Policy.Enabled, MaxDepth: collab.Policy.Depth.MaxDepth, DepthSource: collab.Policy.Depth.Source}
}

// switchedOffCollaboration answers as the engine does with collaboration off: no new helper, while a helper
// attached before the switch keeps its commands.
type switchedOffCollaboration struct {
	engine.CollaborationAPI
	calls []string
}

func (c *switchedOffCollaboration) TaskTree(string) ([]assistants.Task, error) { return nil, nil }

func (c *switchedOffCollaboration) Attach(context.Context, orchestrator.AttachRequest) (assistants.TaskID, error) {
	return "", &state.OperationRejectedError{Code: assistants.CodeFeatureDisabled, Reason: "collaboration is disabled"}
}

func (c *switchedOffCollaboration) ContinueTask(_ context.Context, id assistants.TaskID) error {
	c.calls = append(c.calls, "continue "+string(id))
	return nil
}

func (c *switchedOffCollaboration) CancelTask(_ context.Context, id assistants.TaskID) error {
	c.calls = append(c.calls, "cancel "+string(id))
	return nil
}

func (c *switchedOffCollaboration) WaiveTask(_ context.Context, id assistants.TaskID, _ state.Actor, reason string) error {
	c.calls = append(c.calls, "waive "+string(id)+" "+reason)
	return nil
}

// A required helper attached before collaboration was switched off still blocks its stage, so the dashboard
// keeps its task tree and the commands that release it; only the capability and new helpers stay off.
func TestWireCollaboration_KeepsExistingHelpersReachableWhenSwitchedOff(t *testing.T) {
	store, err := implstate.Open(t.TempDir(), []string{"s1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	api := &switchedOffCollaboration{}
	cfg := server.Config{Store: store, RedactSecrets: testenv.RedactSecrets}
	wireCollaboration(&cfg, engine.Capabilities{}, api, nil) // the discussion is not wired with collaboration off
	handler := server.New(cfg).Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}

	if w := do(http.MethodGet, "/api/stages/s1/assistants", ""); w.Code != http.StatusOK {
		t.Fatalf("task tree: %d %s, want 200", w.Code, w.Body.String())
	}
	for _, action := range []string{"continue", "cancel"} {
		if w := do(http.MethodPost, "/api/assistants/t-1/"+action, ""); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s, want 200", action, w.Code, w.Body.String())
		}
	}
	if w := do(http.MethodPost, "/api/assistants/t-1/waive", `{"reason":"accepted"}`); w.Code != http.StatusOK {
		t.Errorf("waive: %d %s, want 200", w.Code, w.Body.String())
	}
	if got := strings.Join(api.calls, ", "); got != "continue t-1, cancel t-1, waive t-1 accepted" {
		t.Errorf("engine calls = %s", got)
	}

	if w := do(http.MethodPost, "/api/stages/s1/assistants", `{"request_id":"r1","profile_id":"reviewer"}`); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "feature_disabled") {
		t.Errorf("attach: %d %s, want the engine's 404 feature_disabled", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/assistant-profiles", "/api/stages/s1/discussion"} {
		if w := do(http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404 with the capability off", path, w.Code)
		}
	}
	var status map[string]json.RawMessage
	var caps map[string]bool
	if err := json.NewDecoder(do(http.MethodGet, "/api/status", "").Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(status["capabilities"], &caps); err != nil || caps["collaboration"] {
		t.Fatalf("capabilities = %v (%v), want collaboration false", caps, err)
	}
}
