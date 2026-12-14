//go:build unix

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/pkg/runregistry"
)

// --listen-any-port serves the API on the socket opened up front; the record carries that very port and the run
// keeps its human control (MCP and the API stay mounted).
func TestRunRegistry_ListenAnyPort(t *testing.T) {
	fx := newModeFixture(t, modeCore, "auto.yaml", "")
	dir := fx.useHome()
	args := []string{"run", fx.flowPath, "--dir", fx.root, "--mode", "core", "--listen-any-port"}
	child := startAfmChild(t, fx.root, fx.env, args...)
	interruptOnCleanup(t, child)

	rec := waitRecord(t, dir, "a ready record", func(r runregistry.Record) bool { return r.Ready && r.APIURL != "" })
	fx.port = mustPort(t, rec.APIURL)
	if fx.port == 0 {
		t.Fatalf("record endpoint %q has no port", rec.APIURL)
	}
	fx.waitReady(child)
	if names := mcpToolNames(t, fx.base()+"/mcp"); len(names) == 0 {
		t.Error("no MCP tools on the --listen-any-port API")
	}
}

// Docker: the host-side afm registers the published endpoint, the container gets the pinned port and the
// instance id, and the container itself does not register.
func TestRunRegistry_DockerHostRegistersPublishedEndpoint(t *testing.T) {
	fx := &coreFixture{cycleFixture: newExitOnFailFixture(t)}
	t.Setenv("AFM_IN_DOCKER", "")
	t.Cleanup(config.SwapContainerMarkerPresent(func() bool { return false }))
	t.Setenv("AFM_USE_DOCKER", "1")
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	home := t.TempDir()
	t.Setenv("HOME", home)
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // test fixture: an executable stub
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	fx.writeProjectConfig(t, "server:\n  open_browser: false\n")

	instanceID := runregistry.NewInstanceID()
	var argv []string
	var seen []runregistry.Record
	docker.SetExecFunc(func(_ string, got []string, _ []string) error {
		argv = got
		seen, _ = runregistry.List(runregistry.Dir(home))
		return nil
	})
	t.Cleanup(docker.ResetExecFunc)
	args := []string{"run", fx.flowPath, "--dir", fx.root, "--mode", "core", "--listen-any-port", "--instance-id", instanceID, "--task", "secret task text"}
	prevArgs := os.Args
	os.Args = append([]string{"afm"}, args...)
	t.Cleanup(func() { os.Args = prevArgs })

	var code int
	captureOutput(t, func() { code = runMain(args) })
	if code != 0 {
		t.Fatalf("runMain = %d, want 0", code)
	}
	if len(seen) != 1 || seen[0].InstanceID != instanceID || !seen[0].Docker || !strings.HasPrefix(seen[0].APIURL, "http://127.0.0.1:") {
		t.Fatalf("records while the container ran = %+v, want one host-side docker record", seen)
	}
	port := mustPort(t, seen[0].APIURL)
	joined := strings.Join(argv, " ")
	for _, want := range []string{
		fmt.Sprintf("-p 127.0.0.1:%d:%d", port, port),
		fmt.Sprintf("--port=%d", port),
		"--listen-any-port=false",
		"--instance-id=" + instanceID,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("docker argv lacks %q: %v", want, argv)
		}
	}
	if strings.Contains(joined, "secret task text") || !strings.Contains(joined, "--task=@") {
		t.Errorf("docker argv must carry the task as a file, not as text: %v", argv)
	}
	if records, _ := runregistry.List(runregistry.Dir(home)); len(records) != 0 {
		t.Errorf("records left after the host exited: %+v", records)
	}
}

// Inside the container nothing registers: the host publishes the container's endpoint.
func TestRunRegistry_ContainerDoesNotRegister(t *testing.T) {
	fx := &coreFixture{cycleFixture: newCycleFixture(t)}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AFM_IN_DOCKER", "1")
	t.Cleanup(config.SwapContainerMarkerPresent(func() bool { return true }))
	t.Setenv("AFM_WORKTREES", "0")
	t.Setenv("AFM_BROWSER", "0")
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	fx.writeProjectConfig(t, "server:\n  open_browser: false\n")
	port, err := pickFreeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	// The dashboard hold after a finished run would wait for a tab that never comes.
	prevDrain := drainDashboard
	drainDashboard = func(context.Context, func() int) {}
	t.Cleanup(func() { drainDashboard = prevDrain })

	var code int
	captureOutput(t, func() {
		code = runMain([]string{"run", fx.flowPath, "--dir", fx.root, "--port", strconv.Itoa(port)})
	})
	if code != 0 {
		t.Fatalf("runMain = %d, want 0", code)
	}
	if records, _ := runregistry.List(runregistry.Dir(home)); len(records) != 0 {
		t.Errorf("the container registered itself: %+v", records)
	}
}

// useHome gives the child a HOME the test can read and returns its run registry directory.
func (fx *modeFixture) useHome() string {
	fx.t.Helper()
	home := fx.t.TempDir()
	fx.env = append(fx.env, "HOME="+home)
	return runregistry.Dir(home)
}

func TestRunRegistry_NativeRunPublishesAndRemovesItsRecord(t *testing.T) {
	fx := newModeFixture(t, modeCore, "auto.yaml", "")
	dir := fx.useHome()
	instanceID := runregistry.NewInstanceID()
	child := fx.start("--instance-id", instanceID, "--launch-id", "launch-7")
	runID := fx.waitReady(child)

	rec := waitRecord(t, dir, "a ready record", func(r runregistry.Record) bool { return r.Ready })
	if rec.InstanceID != instanceID || rec.LaunchID != "launch-7" || rec.RunID != runID {
		t.Errorf("record = %+v, want instance %s, launch launch-7, run %s", rec, instanceID, runID)
	}
	if rec.APIURL != fmt.Sprintf("http://127.0.0.1:%d", fx.port) || rec.Mode != modeCore || !rec.MCP || rec.Dashboard || rec.Docker {
		t.Errorf("record endpoint/flags = %+v", rec)
	}
	if rec.Project.Root == "" || rec.RunsDir == "" || rec.PID != child.cmd.Process.Pid || rec.ProcessStart == "" {
		t.Errorf("record identity = %+v", rec)
	}
	info, err := os.Stat(filepath.Join(dir, instanceID+".json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("record file = %v, %v; want mode 600", info, err)
	}

	code, body, _ := fx.call(http.MethodGet, "/api/runtime", "", nil)
	if code != http.StatusOK || !strings.Contains(body, `"instance_id":"`+instanceID+`"`) {
		t.Errorf("/api/runtime = %d %s, want the instance id", code, body)
	}

	child.interrupt(t)
	if records, _ := runregistry.List(dir); len(records) != 0 {
		t.Errorf("records left after a clean exit: %+v", records)
	}
}

// A repeating process keeps one record and lists the earlier runs of its cycles.
func TestRunRegistry_RepeatKeepsHistory(t *testing.T) {
	fx := newModeFixture(t, modeCore, "repeat.yaml", "")
	dir := fx.useHome()
	child := fx.start()
	child.waitOutput(t, "afm: starting cycle 2")

	rec := waitRecord(t, dir, "a record with history", func(r runregistry.Record) bool { return len(r.PreviousRunIDs) == 1 })
	if rec.RunID == "" || rec.PreviousRunIDs[0] == rec.RunID {
		t.Errorf("record = %+v, want the second run with the first in the history", rec)
	}
}
