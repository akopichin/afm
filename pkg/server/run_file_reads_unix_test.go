//go:build unix

package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	implstagefiles "github.com/akopichin/afm-engine/engine/inspection/stagefiles"
)

// runFileRoute is one GET route that serves a file an agent can write inside the run directory.
type runFileRoute struct {
	name, url, rel string
}

func runFileRoutes() []runFileRoute {
	return []runFileRoute{
		{"plan", "/api/stages/" + testStageID + "/plan", filepath.Join(testStageID, "plan.md")},
		{"verify report", "/api/stages/" + testStageID + "/verify/v1/report", filepath.Join(testStageID, implstagefiles.ReportRelPath("v1"))},
		{"assistant raw", "/api/assistants/t-1/raw", implorchestrator.TaskRawResultRelPath("t-1")},
		{"artifact", "/api/stages/" + testStageID + "/artifacts/a.png", filepath.Join(testStageID, "artifacts", "a.png")},
	}
}

// getWithin serves a GET through the whole handler and fails instead of hanging; release unblocks a reader
// left waiting on a FIFO.
func getWithin(t *testing.T, srv *Server, url string, release func()) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		done <- w
	}()
	select {
	case w := <-done:
		return w
	case <-time.After(5 * time.Second):
		release()
		<-done
		t.Fatalf("GET %s blocked", url)
		return nil
	}
}

// mkfifoReleasable creates a FIFO at path and returns a function that opens and closes its writing end.
func mkfifoReleasable(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFO support: %v", err)
	}
	return func() {
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	}
}

func TestRunFileRoutes_RefuseAFIFOWithoutBlocking(t *testing.T) {
	for _, route := range runFileRoutes() {
		t.Run(route.name, func(t *testing.T) {
			srv := newTestServer(t, Config{AssistantsReader: &fakeAssistantsReader{}})
			release := mkfifoReleasable(t, filepath.Join(srv.runDir, route.rel))
			if w := getWithin(t, srv, route.url, release); w.Code != http.StatusNotFound {
				t.Fatalf("status %d, want 404: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestRunFileRoutes_DoNotFollowASymlink(t *testing.T) {
	for _, route := range runFileRoutes() {
		t.Run(route.name, func(t *testing.T) {
			srv := newTestServer(t, Config{AssistantsReader: &fakeAssistantsReader{}})
			target := filepath.Join(srv.runDir, "private.png")
			writePNG(t, target, 2, 2)
			link := filepath.Join(srv.runDir, route.rel)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			// A relative target stays inside the run directory, which os.Root alone would follow.
			rel, err := filepath.Rel(filepath.Dir(link), target)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(rel, link); err != nil {
				t.Fatal(err)
			}
			if w := getWithin(t, srv, route.url, func() {}); w.Code != http.StatusNotFound {
				t.Fatalf("status %d, want 404: the route followed a symlink", w.Code)
			}
		})
	}
}

func TestRunFileRoutes_DoNotFollowASymlinkedDirectory(t *testing.T) {
	srv := newTestServer(t, Config{})
	elsewhere := filepath.Join(srv.runDir, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "plan.md"), []byte("not this stage's plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(srv.runDir, testStageID)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(srv.runDir, testStageID)); err != nil {
		t.Fatal(err)
	}
	if w := getWithin(t, srv, "/api/stages/"+testStageID+"/plan", func() {}); w.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404: the plan was read through a symlinked stage directory", w.Code)
	}
}

func TestPlanRoute_NotFoundBodyHasNoPath(t *testing.T) {
	srv := newTestServer(t, Config{})
	w := getWithin(t, srv, "/api/stages/"+testStageID+"/plan", func() {})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", w.Code)
	}
	if strings.Contains(w.Body.String(), srv.runDir) {
		t.Fatalf("the 404 body names the run directory: %q", w.Body.String())
	}
}

func TestPlanRoute_RefusesAnOversizedPlan(t *testing.T) {
	srv := newTestServer(t, Config{})
	path := filepath.Join(srv.runDir, testStageID, "plan.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 4<<20+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := getWithin(t, srv, "/api/stages/"+testStageID+"/plan", func() {}); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", w.Code)
	}
}

func TestEventsReplay_SkipsAFIFOPhaseLogWithoutBlocking(t *testing.T) {
	srv := newTestServer(t, Config{})
	release := mkfifoReleasable(t, filepath.Join(srv.runDir, testStageID, "planning.jsonl"))
	if w := getWithin(t, srv, "/api/events", release); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}

func TestEventsReplay_DoesNotFollowASymlinkedPhaseLog(t *testing.T) {
	srv := newTestServer(t, Config{})
	target := filepath.Join(srv.runDir, "elsewhere.jsonl")
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"LinkedTool","input":{"command":"ls"}}]}}` + "\n"
	if err := os.WriteFile(target, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srv.runDir, testStageID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(srv.runDir, testStageID, "planning.jsonl")); err != nil {
		t.Fatal(err)
	}
	if out := reconstructAgentActions(srv.runDir, testStageID); len(out) != 0 {
		t.Fatalf("a symlinked phase log was replayed: %+v", out)
	}
}
