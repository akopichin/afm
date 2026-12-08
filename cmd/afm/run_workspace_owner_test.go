package main

import (
	"context"
	"path/filepath"
	"testing"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/server/workspace"
)

// observedWorkspace records each Close together with what onClose saw at that moment; the run reaches no other
// method in these tests.
type observedWorkspace struct {
	workspace.FS
	onClose func() string
	seen    []string
}

func (w *observedWorkspace) Close() error {
	w.seen = append(w.seen, w.onClose())
	return nil
}

// executeFlow — единственный владелец workspace: он закрывает его ровно один раз и только после того, как ран закрыт,
// потому что ран читает файлы через него до своего Close.
func TestExecuteFlow_ClosesTheWorkspaceOnceAfterTheRunClosed(t *testing.T) {
	fx := newExitOnFailFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	f, err := flow.ParseFile(fx.flowPath)
	if err != nil {
		t.Fatal(err)
	}
	port, err := pickFreeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	noTab := false
	cfg := config.Config{Server: config.ServerConfig{Port: &port, OpenBrowser: &noTab}}
	prevDrain := drainDashboard
	drainDashboard = func(context.Context, func() int) {}
	t.Cleanup(func() { drainDashboard = prevDrain })
	ws := &observedWorkspace{onClose: func() string {
		dirs := fx.runDirs()
		if len(dirs) != 1 {
			return "closed without a run"
		}
		lock, err := implstate.TryLockRun(filepath.Join(fx.root, ".afm", "runs", dirs[0]))
		if err != nil {
			return "closed while the run was still open"
		}
		_ = lock.Close()
		return "closed after the run"
	}}
	prevOpen := openWorkspace
	openWorkspace = func(bool) workspace.FS { return ws }
	t.Cleanup(func() { openWorkspace = prevOpen })

	var runErr error
	_, _ = captureOutput(t, func() {
		_, runErr = executeFlow(context.Background(), f, cfg, nil, runOptions{launch: launchDashboard, runName: f.Name})
	})

	if runErr != nil {
		t.Fatalf("executeFlow = %v", runErr)
	}
	if len(ws.seen) != 1 || ws.seen[0] != "closed after the run" {
		t.Fatalf("workspace closes = %q, want exactly one, after the run", ws.seen)
	}
}
