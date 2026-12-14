//go:build unix

package serve

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm/pkg/runregistry"
)

type appEnv struct {
	opts    Options
	out     string
	project string
}

func newAppEnv(t *testing.T) *appEnv {
	t.Helper()
	e := &appEnv{out: filepath.Join(t.TempDir(), "out.jsonl"), project: t.TempDir()}
	regDir := t.TempDir()
	e.opts = Options{
		StateDir:    filepath.Join(t.TempDir(), "serve"),
		RegistryDir: regDir,
		Config: Config{
			Projects:  []Project{{ID: "app", Path: e.project}},
			Pipelines: []Pipeline{{ID: "dev", Source: "/p"}},
			Limits:    Limits{MaxRunning: 4, MaxStarting: 2},
		},
		Binary: os.Args[0],
		Env: []string{
			fakeEnv + "=1", "SERVE_FAKE_OUT=" + e.out, "SERVE_FAKE_REGISTRY=" + regDir, "SERVE_FAKE_BEHAVIOR=hold",
			"PATH=" + os.Getenv("PATH"),
		},
		Groups: AllHostGroups(),
		Port:   0,
	}
	return e
}

func (e *appEnv) open(t *testing.T) *App {
	t.Helper()
	app, err := Open(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func serveInBackground(t *testing.T, app *App) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx) }()
	var once bool
	stop = func() error {
		if once {
			return nil
		}
		once = true
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(15 * time.Second):
			t.Fatal("Serve did not return after its context ended")
			return nil
		}
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func TestOpenRefusesASecondHostAndNamesTheFirst(t *testing.T) {
	e := newAppEnv(t)
	first := e.open(t)
	stop := serveInBackground(t, first)
	defer func() { _ = stop() }()

	_, err := Open(e.opts)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("second Open error = %v, want *LockedError", err)
	}
	if locked.Info.PID != os.Getpid() || locked.Info.Endpoint != first.Endpoint() {
		t.Errorf("the refusal names %+v, want this host at %s", locked.Info, first.Endpoint())
	}
}

func TestOpenRemovesRecordsOfExitedProcessesOnly(t *testing.T) {
	e := newAppEnv(t)
	gone := exec.Command("true")
	_ = gone.Run()
	deadMarker := "1"
	liveMarker, _ := runregistry.ProcessStart(os.Getpid())
	dead := runregistry.Record{InstanceID: testInstance, PID: gone.Process.Pid, ProcessStart: deadMarker, UpdatedAt: time.Now()}
	silent := runregistry.Record{InstanceID: otherInstance, PID: os.Getpid(), ProcessStart: liveMarker, UpdatedAt: time.Now()}
	for _, rec := range []runregistry.Record{dead, silent} {
		if err := runregistry.Publish(e.opts.RegistryDir, rec); err != nil {
			t.Fatal(err)
		}
	}
	app := e.open(t)
	defer app.Close()
	records, _ := runregistry.List(e.opts.RegistryDir)
	if len(records) != 1 || records[0].InstanceID != otherInstance {
		t.Errorf("records after Open = %+v, want only the live process's", records)
	}
}

// Stopping the host must not stop what it started; a new host then finds the run and starts nothing again.
func TestShutdownLeavesRunsRunningAndARestartAdoptsThem(t *testing.T) {
	e := newAppEnv(t)
	first := e.open(t)
	stop := serveInBackground(t, first)
	receipt, err := first.launcher.Start(StartRequest{RequestID: "r1", Project: "app", Pipeline: "dev", Mode: ModeCore})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(receipt.PID, syscall.SIGKILL) })
	eventually(t, "the launch to become ready", func() bool {
		r, _ := first.host.Receipt(receipt.LaunchID)
		return r.State == StateReady
	})

	if err := stop(); err != nil {
		t.Fatalf("Serve = %v", err)
	}
	if err := syscall.Kill(receipt.PID, 0); err != nil {
		t.Fatalf("the run died with the host: %v", err)
	}
	if r, _ := first.host.Receipt(receipt.LaunchID); r.State != StateReady {
		t.Errorf("shutdown changed the receipt to %s", r.State)
	}

	second := e.open(t)
	serveInBackground(t, second)
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "t", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &sdkmcp.StreamableClientTransport{Endpoint: second.Endpoint()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	body, isErr := callOn(t, cs, toolRunsList, nil)
	rows, _ := body["runs"].([]any)
	if isErr || len(rows) != 1 {
		t.Fatalf("runs after restart = %v", body)
	}
	row := rows[0].(map[string]any)
	if row["ownership"] != "managed" || row["liveness"] != "active" || row["run_id"] != "fake-1" {
		t.Errorf("the restarted host sees %v", row)
	}
	if n := len(readReports(t, e.out)); n != 1 {
		t.Errorf("children started = %d, want one: a restart must not start the run again", n)
	}
}

func TestEndpointIsPublishedInHostJSON(t *testing.T) {
	e := newAppEnv(t)
	app := e.open(t)
	defer app.Close()
	if got := readHostInfo(e.opts.StateDir); got.Endpoint != app.Endpoint() || got.PID != os.Getpid() {
		t.Errorf("host.json = %+v, endpoint %s", got, app.Endpoint())
	}
}

// longEnded is when a launch ended so long ago that the host forgets it.
func longEnded() time.Time { return time.Now().Add(-endedLaunchKept - time.Hour) }

func TestOpenForgetsLaunchesThatEndedLongAgo(t *testing.T) {
	e := newAppEnv(t)
	h, err := AcquireHost(e.opts.StateDir, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id := endLaunch(t, h, "req", longEnded(), exitedLaunch)
	h.Close()

	app := e.open(t)
	defer app.Close()
	if _, err := app.host.Receipt(id); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("receipt after Open: %v, want removed", err)
	}
	if _, err := os.Stat(app.host.LogPath(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("log after Open: %v, want removed", err)
	}
}

// At start the host saves on the receipt the cycles a gone process's record names, then removes the record: that
// save must not restart the seven days of a launch that ended long ago.
func TestOpenForgetsALaunchWhoseRecordAddsACycle(t *testing.T) {
	e := newAppEnv(t)
	h, err := AcquireHost(e.opts.StateDir, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id := endLaunch(t, h, "req", longEnded(), func(r *Receipt) { exitedLaunch(r); r.RunID = "run-1" })
	// Written before receipts kept the moment a launch ended.
	r, _ := h.Receipt(id)
	r.EndedAt = time.Time{}
	if err := writeJSON(h.receiptPath(id), r); err != nil {
		t.Fatal(err)
	}
	h.Close()
	rec := runregistry.Record{
		InstanceID: r.InstanceID, LaunchID: id, PID: r.PID, ProcessStart: "gone", RunID: "run-2",
		PreviousRunIDs: []string{"run-1"}, UpdatedAt: time.Now(),
	}
	if err := runregistry.Publish(e.opts.RegistryDir, rec); err != nil {
		t.Fatal(err)
	}

	app := e.open(t)
	defer app.Close()
	if r, err := app.host.Receipt(id); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("receipt after Open: %+v, %v; want removed", r, err)
	}
}

// The retention ticker forgets ended launches even when the host releases no finished runs and nobody lists them,
// also when the killed process left its registry record behind.
func TestRetentionForgetsLaunchesWithoutReleaseAfter(t *testing.T) {
	e := newAppEnv(t)
	app := e.open(t)
	defer app.Close()
	id := endLaunch(t, app.host, "req", longEnded(), exitedLaunch)
	r, _ := app.host.Receipt(id)
	if err := runregistry.Publish(e.opts.RegistryDir, runregistry.Record{
		InstanceID: r.InstanceID, LaunchID: id, PID: r.PID, ProcessStart: "killed", RunID: "run-1", UpdatedAt: longEnded(),
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := app.startRetention(ctx, 10*time.Millisecond)
	defer func() { cancel(); <-done }()

	eventually(t, "the ended launch to be forgotten", func() bool {
		_, err := app.host.Receipt(id)
		return errors.Is(err, os.ErrNotExist)
	})
}

// While the run registry cannot be read, a retention pass removes nothing, not even a launch that ended long ago.
func TestRetentionRemovesNothingWhileTheRegistryIsUnreadable(t *testing.T) {
	e := newAppEnv(t)
	lines := make(logLines, 16)
	e.opts.Log = lines
	app := e.open(t)
	defer app.Close()
	id := endLaunch(t, app.host, "req", longEnded(), exitedLaunch)
	// A file in place of the directory fails the read for every user, root too.
	if err := os.RemoveAll(e.opts.RegistryDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.opts.RegistryDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := app.startRetention(ctx, 10*time.Millisecond)
	defer func() { cancel(); <-done }()

	line := lines.next(t)
	if !strings.HasPrefix(line, "kept every ended launch") {
		t.Errorf("the pass logged %q, want it to keep every ended launch", line)
	}
	if _, err := app.host.Receipt(id); err != nil {
		t.Errorf("receipt: %v, want kept", err)
	}
	if _, err := os.Stat(app.host.LogPath(id)); err != nil {
		t.Errorf("log: %v, want kept", err)
	}
}

// logLines hands the host's log lines to a test; lines past its buffer are dropped.
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	select {
	case l <- string(p):
	default:
	}
	return len(p), nil
}

func (l logLines) next(t *testing.T) string {
	t.Helper()
	select {
	case line := <-l:
		return line
	case <-time.After(10 * time.Second):
		t.Fatal("the host logged nothing")
		return ""
	}
}
