package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	implbus "github.com/akopichin/afm-engine/testkit/orchestrator/bus"
	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/pkg/server/workspace"
)

// fakeFS is a workspace.FS test double: Roots returns a configurable number of entries.
type fakeFS struct {
	roots      int
	files      map[string]workspace.File
	search     workspace.SearchResult
	changes    workspace.ChangeList
	changesErr error
}

func (f fakeFS) Roots() []workspace.RootView {
	views := make([]workspace.RootView, f.roots)
	for i := range views {
		views[i] = workspace.RootView{ID: "root", Label: "root"}
	}
	return views
}

func (f fakeFS) HasWorktrees(context.Context, string) bool { return false }

func (f fakeFS) List(context.Context, string, string, string) (workspace.Page, error) {
	return workspace.Page{}, workspace.ErrNotFound
}

func (f fakeFS) Reference(context.Context, string, string) (workspace.Reference, error) {
	return workspace.Reference{}, workspace.ErrNotFound
}

func (f fakeFS) Read(_ context.Context, _ string, path string) (workspace.File, error) {
	if path == "bin" {
		return workspace.File{}, workspace.ErrBinary
	}
	if file, ok := f.files[path]; ok {
		return file, nil
	}
	return workspace.File{}, workspace.ErrNotFound
}

func (f fakeFS) Diff(context.Context, string, string) (workspace.Diff, error) {
	return workspace.Diff{}, workspace.ErrNotFound
}

func (f fakeFS) Changes(context.Context, string, workspace.ChangeMode) (workspace.ChangeList, error) {
	return f.changes, f.changesErr
}

func (f fakeFS) Search(_ context.Context, _ string, query string) (workspace.SearchResult, error) {
	if query == "" {
		return workspace.SearchResult{}, workspace.ErrInvalidRootOrPath
	}
	return f.search, nil
}

func (f fakeFS) Close() error {
	return nil
}

// newTestServer builds a minimal Server for capability tests, reusing the same store/bus setup as
// setupTestServer but allowing the caller to override Workspace.
func newTestServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	runDir := t.TempDir()
	store, err := implstate.Open(runDir, []string{testStageID})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg.RunDir = runDir
	cfg.Store = store
	if cfg.UIBus == nil {
		cfg.UIBus = implbus.NewUIBus()
	}
	srv := newServer(cfg)
	srv.useFakes(fakeStageActions{}, nil)
	return srv
}

func decodeStatus(t *testing.T, srv *Server) statusResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/status: expected 200, got %d", w.Code)
	}
	var resp statusResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode /api/status response: %v", err)
	}
	return resp
}

func TestStatus_CapabilityReflectsWorkspace(t *testing.T) {
	// with a fake FS exposing one root -> true
	srvOn := newTestServer(t, Config{Workspace: fakeFS{roots: 1}})
	if !decodeStatus(t, srvOn).Capabilities.FileBrowser {
		t.Error("expected file_browser=true")
	}
	// nil workspace (host mode) -> false
	srvOff := newTestServer(t, Config{})
	if decodeStatus(t, srvOff).Capabilities.FileBrowser {
		t.Error("expected file_browser=false")
	}
}

// writableStore and writableBus give tests the concrete store and bus behind the server's read-only views.
func writableStore(s *Server) *implstate.Store { return s.store.(*implstate.Store) }

func writableBus(s *Server) *implbus.UIBus { return s.uiBus.(*implbus.UIBus) }

// newServer is New for tests that do not care about secret redaction.
func newServer(cfg Config) *Server {
	if cfg.RedactSecrets == nil {
		cfg.RedactSecrets = func(text string) string { return text }
	}
	return New(cfg)
}

func TestNew_RequiresSecretRedactor(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New without RedactSecrets must panic: a server that logs errors needs the run's redactor")
		}
	}()
	New(Config{})
}
