//go:build unix

package serve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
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

// The retention ticker alone, with no listing, keeps a lost launch whose process published its record after the host
// called it lost, and counts the seven days from the exit it then proves.
func TestRetentionKeepsALostLaunchWhoseProcessRuns(t *testing.T) {
	e := newAppEnv(t)
	app := e.open(t)
	defer app.Close()
	id := endLaunch(t, app.host, "req", longEnded(), func(r *Receipt) { r.State = StateLost })
	r, _ := app.host.Receipt(id)
	const pid = 4242
	if err := runregistry.Publish(e.opts.RegistryDir, runregistry.Record{
		InstanceID: r.InstanceID, LaunchID: id, PID: pid, ProcessStart: "m1", APIURL: "http://127.0.0.1:9", RunID: "run-1",
		UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	var alive atomic.Bool
	alive.Store(true)
	d := app.inventory.Discovery
	d.Probe = func(context.Context, string) (Runtime, error) {
		if alive.Load() {
			return Runtime{ProtocolVersion: 1, RunID: "run-1", InstanceID: r.InstanceID, Ready: true}, nil
		}
		return Runtime{}, errors.New("connection refused")
	}
	d.ProcessStart = func(p int) (string, error) {
		if p == pid && alive.Load() {
			return "m1", nil
		}
		return "", fs.ErrNotExist
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := app.startRetention(ctx, 10*time.Millisecond)
	defer func() { cancel(); <-done }()

	eventually(t, "the lost launch bound to its running process", func() bool {
		r, err := app.host.Receipt(id)
		if errors.Is(err, os.ErrNotExist) {
			t.Fatal("the ticker forgot a launch whose process runs")
		}
		return err == nil && r.PID == pid && !r.ended()
	})
	alive.Store(false)
	eventually(t, "the exit of its process proven", func() bool {
		r, err := app.host.Receipt(id)
		if errors.Is(err, os.ErrNotExist) {
			t.Fatal("the ticker forgot the launch at its exit")
		}
		return err == nil && r.ProcessGone
	})
	if r, _ := app.host.Receipt(id); time.Since(r.EndedAt) > time.Minute {
		t.Errorf("ended at %v, want the moment its exit was proven", r.EndedAt)
	}
}

// Stopping the host ends a retention pass at once, even while it waits for a probe. The probe it cut short proves no
// exit, and an interrupted pass forgets nothing: a launch it did not look at may be a run that still answers.
func TestStoppingRetentionCutsItsProbeShort(t *testing.T) {
	e := newAppEnv(t)
	app := e.open(t)
	defer app.Close()
	// Docker runs whose host-side processes are gone: only their containers' answers keep them.
	runs := []struct {
		request string
		end     func(*Receipt)
	}{
		{"answered-after-its-end", func(r *Receipt) { r.State, r.PID, r.ProcessStart = StateExited, 4242, "m1" }},
		{"ended-long-ago", func(r *Receipt) { r.State, r.PID, r.ProcessStart, r.ProcessGone = StateExited, 4243, "m1", true }},
	}
	var ids []string
	for i, run := range runs {
		id := endLaunch(t, app.host, run.request, longEnded().Add(time.Duration(i)*time.Minute), run.end)
		r, _ := app.host.Receipt(id)
		if err := runregistry.Publish(e.opts.RegistryDir, runregistry.Record{
			InstanceID: r.InstanceID, LaunchID: id, PID: r.PID, ProcessStart: "m1", Docker: true,
			APIURL: fmt.Sprintf("http://127.0.0.1:%d", 9+i), RunID: "run-1", UpdatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var probes atomic.Int32
	entered := make(chan struct{}, len(runs))
	d := app.inventory.Discovery
	d.Probe = func(ctx context.Context, _ string) (Runtime, error) {
		probes.Add(1)
		entered <- struct{}{}
		<-ctx.Done()
		return Runtime{}, ctx.Err()
	}
	d.ProcessStart = func(int) (string, error) { return "", fs.ErrNotExist }
	ctx, cancel := context.WithCancel(context.Background())
	done := app.startRetention(ctx, 10*time.Millisecond)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the retention pass never probed")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the retention pass still waits for its probe after the stop")
	}
	if n := probes.Load(); n != 1 {
		t.Errorf("%d probes, want the pass to end with the one it was waiting for", n)
	}
	if r, _ := app.host.Receipt(ids[0]); r.ProcessGone {
		t.Errorf("receipt %+v: the probe cut short ended the launch", r)
	}
	if _, err := app.host.Receipt(ids[1]); err != nil {
		t.Errorf("the interrupted pass forgot a launch it did not look at: %v", err)
	}
}
