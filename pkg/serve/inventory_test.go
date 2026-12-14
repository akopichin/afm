package serve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akopichin/afm/pkg/runregistry"
)

func newInventory(t *testing.T, w *fakeWorld) (*Inventory, *Host, string) {
	t.Helper()
	h, _ := acquire(t)
	regDir := t.TempDir()
	w.now = now0
	return &Inventory{Host: h, Discovery: w.discovery(regDir), Now: func() time.Time { return now0 }}, h, regDir
}

func publish(t *testing.T, dir string, mutate func(*runregistry.Record)) runregistry.Record {
	t.Helper()
	rec := baseRecord()
	if mutate != nil {
		mutate(&rec)
	}
	if err := runregistry.Publish(dir, rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// launchInstance is the instance id the host gives the launch accepted for requestID at now0, when the tests accept
// their launches.
func launchInstance(requestID string) string { return instanceIDFor(LaunchID(requestID), now0) }

// ofLaunch makes a record the process of the host launch accepted for requestID at now0.
func ofLaunch(requestID string) func(*runregistry.Record) {
	return func(r *runregistry.Record) {
		r.LaunchID = LaunchID(requestID)
		r.InstanceID = launchInstance(requestID)
	}
}

func answering(rec runregistry.Record) map[string]Runtime {
	return map[string]Runtime{rec.APIURL: {ProtocolVersion: 1, RunID: rec.RunID, InstanceID: rec.InstanceID, Ready: true}}
}

func TestInventoryOwnership(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1"}}
	inv, h, regDir := newInventory(t, w)
	rec := publish(t, regDir, ofLaunch("req"))
	w.runtimes = answering(rec)

	// Without a receipt a record that claims a launch is only discovered.
	views, err := inv.List(context.Background())
	if err != nil || len(views) != 1 || views[0].Ownership != OwnershipDiscovered {
		t.Fatalf("views = %+v, err = %v", views, err)
	}

	if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
		t.Fatal(err)
	}
	views, _ = inv.List(context.Background())
	if len(views) != 1 || views[0].Ownership != OwnershipManaged || views[0].Launch == nil {
		t.Fatalf("with a receipt: %+v", views)
	}
}

func TestInventoryListsReceiptsWithoutProcess(t *testing.T) {
	w := &fakeWorld{}
	inv, h, _ := newInventory(t, w)
	if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
		t.Fatal(err)
	}
	views, _ := inv.List(context.Background())
	if len(views) != 1 || views[0].Ownership != OwnershipManaged || views[0].Liveness != "" || views[0].Launch.State != StateAccepted {
		t.Errorf("views = %+v", views)
	}
}

func TestResolve(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1"}}
	inv, h, regDir := newInventory(t, w)
	rec := publish(t, regDir, func(r *runregistry.Record) {
		ofLaunch("req")(r)
		r.PreviousRunIDs = []string{"run-0"}
	})
	w.runtimes = answering(rec)
	if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	v, err := inv.Resolve(ctx, "run-1")
	if err != nil || v.InstanceID != rec.InstanceID || v.Endpoint != "http://127.0.0.1:9001" {
		t.Fatalf("Resolve(run-1) = %+v, %v", v, err)
	}
	var changed *RunChangedError
	if _, err := inv.Resolve(ctx, "run-0"); !errors.As(err, &changed) || changed.CurrentRunID != "run-1" {
		t.Errorf("Resolve(old run) error = %v, want run_changed to run-1", err)
	}
	if _, err := inv.Resolve(ctx, "nope"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("Resolve(unknown) error = %v", err)
	}

	w.runtimes = nil
	var unavailable *RunUnavailableError
	if _, err := inv.Resolve(ctx, "run-1"); !errors.As(err, &unavailable) || unavailable.Liveness != LiveUnreachable {
		t.Errorf("Resolve(unreachable) error = %v", err)
	}
}

// A manual run whose endpoint proves its identity is listed as attached and forwarded to, without an explicit
// attach; the host still never signals it and keeps nothing durable for it. Unverified records stay discovered.
func TestVerifiedManualRunIsAttached(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1"}}
	inv, h, regDir := newInventory(t, w)
	rec := publish(t, regDir, nil)
	w.runtimes = answering(rec)
	ctx := context.Background()
	views, err := inv.List(ctx)
	if err != nil || len(views) != 1 || views[0].Ownership != OwnershipAttached || views[0].Liveness != LiveActive {
		t.Fatalf("views = %+v, err = %v", views, err)
	}
	if v, err := inv.Resolve(ctx, "run-1"); err != nil || v.Ownership != OwnershipAttached {
		t.Errorf("Resolve = %+v, %v", v, err)
	}
	ctl := &Controller{Runs: inv}
	if _, err := ctl.Cancel(ctx, "run-1"); !errors.Is(err, ErrNotManaged) {
		t.Errorf("cancel of a verified manual run = %v, want not managed", err)
	}
	if _, err := ctl.Release(ctx, "run-1"); !errors.Is(err, ErrNotManaged) {
		t.Errorf("release of a verified manual run = %v, want not managed", err)
	}
	if list, _ := h.LoadAttached(); len(list) != 0 {
		t.Errorf("listing recorded an attachment: %+v", list)
	}

	// Another instance answers on the run's port: nothing proves the record's process.
	w.runtimes = map[string]Runtime{rec.APIURL: {ProtocolVersion: 1, RunID: "run-1", InstanceID: otherInstance}}
	var unavailable *RunUnavailableError
	if _, err := inv.Resolve(ctx, "run-1"); !errors.As(err, &unavailable) || unavailable.Liveness != LiveIdentityMismatch {
		t.Errorf("a forged record must be refused with its identity mismatch, got %v", err)
	}
	if _, err := ctl.Cancel(ctx, "run-1"); !errors.As(err, &unavailable) || unavailable.Liveness != LiveIdentityMismatch {
		t.Errorf("cancel of a forged record = %v, want identity_mismatch", err)
	}
}

func TestAttach(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1"}}
	inv, h, regDir := newInventory(t, w)
	rec := publish(t, regDir, func(r *runregistry.Record) { r.RunsDir = "/work/.afm/runs" })
	w.runtimes = answering(rec)
	ctx := context.Background()

	got, err := inv.Attach(ctx, rec.APIURL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if got.InstanceID != testInstance || got.RunID != "run-1" || got.RunsDir != "/work/.afm/runs" || got.Endpoint != rec.APIURL {
		t.Errorf("attached = %+v", got)
	}
	// Attaching again replaces the entry instead of adding a second one.
	if _, err := inv.Attach(ctx, rec.APIURL); err != nil {
		t.Fatal(err)
	}
	if list, _ := h.LoadAttached(); len(list) != 1 {
		t.Fatalf("attached = %+v", list)
	}
	v, err := inv.Resolve(ctx, "run-1")
	if err != nil || v.Ownership != OwnershipAttached {
		t.Errorf("Resolve after attach = %+v, %v", v, err)
	}
}

func TestAttachRefusals(t *testing.T) {
	w := &fakeWorld{runtimes: map[string]Runtime{}}
	inv, _, _ := newInventory(t, w)
	ctx := context.Background()
	if _, err := inv.Attach(ctx, "http://192.0.2.1:8080"); err == nil {
		t.Error("a non-loopback endpoint must be refused")
	}
	if _, err := inv.Attach(ctx, "http://127.0.0.1:9"); err == nil {
		t.Error("an endpoint that does not answer must be refused")
	}
	w.runtimes["http://127.0.0.1:9002"] = Runtime{ProtocolVersion: 1}
	if _, err := inv.Attach(ctx, "http://127.0.0.1:9002"); err == nil {
		t.Error("a process without a run must be refused")
	}
}

// An afm that predates instance_id is keyed by endpoint and run: a new run on the same port is not that run.
func TestAttachedWithoutInstanceID(t *testing.T) {
	w := &fakeWorld{runtimes: map[string]Runtime{"http://127.0.0.1:9005": {ProtocolVersion: 1, RunID: "old-1"}}}
	inv, _, _ := newInventory(t, w)
	ctx := context.Background()
	if _, err := inv.Attach(ctx, "http://127.0.0.1:9005"); err != nil {
		t.Fatal(err)
	}
	if v, err := inv.Resolve(ctx, "old-1"); err != nil || v.Liveness != LiveActive {
		t.Fatalf("Resolve = %+v, %v", v, err)
	}
	w.runtimes["http://127.0.0.1:9005"] = Runtime{ProtocolVersion: 1, RunID: "other-2"}
	var unavailable *RunUnavailableError
	if _, err := inv.Resolve(ctx, "old-1"); !errors.As(err, &unavailable) || unavailable.Liveness != LiveIdentityMismatch {
		t.Errorf("after the port got another run: %v", err)
	}
}

// A verified attached instance that repeats serves a new run id: the listing follows it and the earlier id
// still reports run_changed instead of not_found.
func TestAttachedFollowsTheRepeatedRun(t *testing.T) {
	endpoint := "http://127.0.0.1:9007"
	w := &fakeWorld{runtimes: map[string]Runtime{endpoint: {ProtocolVersion: 1, RunID: "run-1", InstanceID: "inst-a"}}}
	inv, h, _ := newInventory(t, w)
	ctx := context.Background()
	if _, err := inv.Attach(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	w.runtimes[endpoint] = Runtime{ProtocolVersion: 1, RunID: "run-2", InstanceID: "inst-a"}

	v, err := inv.Resolve(ctx, "run-2")
	if err != nil || v.RunID != "run-2" || !slices.Equal(v.PreviousRunIDs, []string{"run-1"}) {
		t.Fatalf("Resolve(run-2) = %+v, %v", v, err)
	}
	var changed *RunChangedError
	if _, err := inv.Resolve(ctx, "run-1"); !errors.As(err, &changed) || changed.CurrentRunID != "run-2" {
		t.Errorf("Resolve(run-1) = %v, want run_changed to run-2", err)
	}
	// The history is durable: a third cycle keeps both earlier ids.
	w.runtimes[endpoint] = Runtime{ProtocolVersion: 1, RunID: "run-3", InstanceID: "inst-a"}
	if v, err = inv.Resolve(ctx, "run-3"); err != nil || !slices.Equal(v.PreviousRunIDs, []string{"run-1", "run-2"}) {
		t.Errorf("after the third cycle: %+v, %v", v, err)
	}
	if list, _ := h.LoadAttached(); len(list) != 1 || list[0].RunID != "run-3" {
		t.Errorf("saved attachment = %+v", list)
	}
}

// After the process exits and its registry record is gone, the receipt still resolves the earlier cycles.
func TestFindResolvesEarlierCyclesFromTheReceiptAfterExit(t *testing.T) {
	w := &fakeWorld{}
	inv, h, _ := newInventory(t, w)
	if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UpdateReceipt(LaunchID("req"), now0, func(r *Receipt) {
		r.State, r.RunID, r.PreviousRunIDs, r.RunsDir = StateExited, "run-3", []string{"run-1", "run-2"}, "/work/.afm/runs"
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"run-1", "run-2", "run-3"} {
		v, err := inv.findReportRun(context.Background(), id, "")
		if err != nil || v.RunsDir != "/work/.afm/runs" {
			t.Errorf("find(%s) = %+v, %v", id, v, err)
		}
	}
}

func TestReportFindSelectsTheExactInstance(t *testing.T) {
	inv, h, _ := newInventory(t, &fakeWorld{})
	ctx := context.Background()
	for _, request := range []string{"first", "second"} {
		if _, _, err := h.CreateReceipt(request, baseParams, LaunchIdentity{}, now0); err != nil {
			t.Fatal(err)
		}
		if _, err := h.UpdateReceipt(LaunchID(request), now0, func(r *Receipt) {
			r.State, r.RunID, r.RunsDir = StateExited, "shared-run", "/work/"+request+"/.afm/runs"
			r.InstanceID = launchInstance(request)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, request := range []string{"first", "second"} {
		id := launchInstance(request)
		view, err := inv.findReportRun(ctx, "shared-run", id)
		if err != nil || view.RunsDir != "/work/"+request+"/.afm/runs" {
			t.Errorf("find(shared-run, %s) = %+v, %v", id, view, err)
		}
	}
	if _, err := inv.findReportRun(ctx, "shared-run", "unknown"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("find with unknown instance = %v, want %v", err, ErrRunNotFound)
	}
}

// An active run the host neither launched nor attached still needs an explicit attach.
func TestResolveActiveDiscoveredNeedsAttach(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1"}}
	inv, _, regDir := newInventory(t, w)
	rec := publish(t, regDir, ofLaunch("foreign"))
	w.runtimes = answering(rec)
	if _, err := inv.Resolve(context.Background(), "run-1"); !errors.Is(err, ErrNotOwned) {
		t.Errorf("active discovered run = %v, want not owned", err)
	}
}

// A process that died without removing its record, and the process that resumed its run directory, both name the
// run: the live one is resolved whichever record comes first, and the dead record is removed while listing.
func TestResolvePrefersTheLiveProcessOfARun(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{200: "m2"}}
	inv, _, regDir := newInventory(t, w)
	// Records are listed by file name, so the dead one (pid 100, gone) comes first.
	publish(t, regDir, nil)
	live := publish(t, regDir, func(r *runregistry.Record) {
		r.InstanceID, r.PID, r.ProcessStart, r.APIURL = otherInstance, 200, "m2", "http://127.0.0.1:9002"
	})
	w.runtimes = answering(live)

	v, err := inv.Resolve(context.Background(), "run-1")
	if err != nil || v.InstanceID != otherInstance || v.Ownership != OwnershipAttached {
		t.Fatalf("Resolve(run-1) = %+v, %v; want the live process", v, err)
	}
	records, err := runregistry.List(regDir)
	if err != nil || len(records) != 1 || records[0].InstanceID != otherInstance {
		t.Errorf("registry after listing = %+v, %v; want only the live record", records, err)
	}
}

// Resolving a run probes only the processes that may serve it: one that does not answer delays only the calls
// about its own runs.
func TestResolveProbesOnlyTheProcessesOfTheRun(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{100: "m1", 200: "m2"}}
	inv, _, regDir := newInventory(t, w)
	target := publish(t, regDir, nil)
	publish(t, regDir, func(r *runregistry.Record) {
		r.InstanceID, r.PID, r.ProcessStart, r.APIURL, r.RunID = otherInstance, 200, "m2", "http://127.0.0.1:9002", "run-2"
	})
	w.runtimes = answering(target)
	var probed []string
	probe := inv.Discovery.Probe
	inv.Discovery.Probe = func(ctx context.Context, endpoint string) (Runtime, error) {
		probed = append(probed, endpoint)
		return probe(ctx, endpoint)
	}

	if _, err := inv.Resolve(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(probed, []string{target.APIURL}) {
		t.Errorf("probed %v, want only the endpoint of run-1", probed)
	}
}

// A call given up while its probe is in flight proves nothing about the process: the record of an orphaned
// container that still runs stays, and the next call sees the container again.
func TestGivenUpCallKeepsTheRecordOfARunningContainer(t *testing.T) {
	w := &fakeWorld{}
	inv, _, regDir := newInventory(t, w)
	rec := publish(t, regDir, func(r *runregistry.Record) { r.Docker = true })
	w.runtimes = answering(rec)
	probe := inv.Discovery.Probe
	inv.Discovery.Probe = func(ctx context.Context, endpoint string) (Runtime, error) {
		if err := ctx.Err(); err != nil {
			return Runtime{}, err
		}
		return probe(ctx, endpoint)
	}
	given, giveUp := context.WithCancel(context.Background())
	giveUp()

	for name, call := range map[string]func(context.Context) error{
		"List":    func(ctx context.Context) error { _, err := inv.List(ctx); return err },
		"Resolve": func(ctx context.Context) error { _, err := inv.Resolve(ctx, "run-1"); return err },
	} {
		_ = call(given)
		if records, err := runregistry.List(regDir); err != nil || len(records) != 1 {
			t.Fatalf("registry after a given-up %s = %+v, %v; want the container's record", name, records, err)
		}
		v, err := inv.Resolve(context.Background(), "run-1")
		if err != nil || v.Liveness != LiveActiveOrphaned {
			t.Errorf("Resolve after a given-up %s = %+v, %v; want the orphaned container", name, v, err)
		}
	}
}

// Listing asks the processes and attached endpoints side by side, never more than maxParallelProbes at once, and
// keeps the order of the records and of attached.json: N hung runs cost one probe timeout, not N.
func TestListProbesSideBySideWithinABound(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{}}
	inv, h, regDir := newInventory(t, w)
	const records, endpoints = maxParallelProbes / 2, maxParallelProbes/2 + 2
	var want []string
	for i := range records {
		runID := fmt.Sprintf("run-%d", i)
		pid := 100 + i
		w.markers[pid] = "m"
		// Instance ids are the file names of the records, so the registry lists them in this order.
		publish(t, regDir, func(r *runregistry.Record) {
			r.InstanceID = fmt.Sprintf("%032d", i)
			r.PID, r.ProcessStart, r.RunID = pid, "m", runID
			r.APIURL = fmt.Sprintf("http://127.0.0.1:%d", 9100+i)
		})
		want = append(want, runID)
	}
	if err := h.UpdateAttached(func([]Attached) []Attached {
		var list []Attached
		for i := range endpoints {
			runID := fmt.Sprintf("attached-%d", i)
			list = append(list, Attached{Endpoint: fmt.Sprintf("http://127.0.0.1:%d", 9200+i), RunID: runID})
			want = append(want, runID)
		}
		return list
	}); err != nil {
		t.Fatal(err)
	}
	var (
		mu             sync.Mutex
		inFlight, most int
	)
	full := make(chan struct{})
	// Once: after the first probes leave, the later ones may fill every slot again.
	fill := sync.OnceFunc(func() { close(full) })
	inv.Discovery.Probe = func(context.Context, string) (Runtime, error) {
		mu.Lock()
		inFlight++
		most = max(most, inFlight)
		if inFlight == maxParallelProbes {
			fill()
		}
		mu.Unlock()
		// One after another, the first probe would wait here alone until the guard.
		select {
		case <-full:
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return Runtime{}, errors.New("connection refused")
	}

	views, err := inv.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range views {
		got = append(got, v.RunID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	if most != maxParallelProbes {
		t.Errorf("at most %d probes were in flight, want %d", most, maxParallelProbes)
	}
}

// A report reads only saved files, so finding its run probes only the processes that may serve it: not an attached
// endpoint without a record whose saved runs do not name it, and with an instance_id no other process.
func TestReportFindProbesOnlyTheProcessesOfTheRun(t *testing.T) {
	const strangerInstance = "00000000000000000000000000000003"
	w := &fakeWorld{markers: map[int]string{100: "m1", 200: "m2"}}
	inv, h, regDir := newInventory(t, w)
	target := publish(t, regDir, nil)
	// An earlier cycle of another process had the same run id.
	other := publish(t, regDir, func(r *runregistry.Record) {
		r.InstanceID, r.PID, r.ProcessStart, r.APIURL, r.RunID = otherInstance, 200, "m2", "http://127.0.0.1:9002", "run-2"
		r.PreviousRunIDs = []string{"run-1"}
	})
	if err := h.UpdateAttached(func([]Attached) []Attached {
		return []Attached{{Endpoint: "http://127.0.0.1:9003", RunID: "run-3", InstanceID: strangerInstance}}
	}); err != nil {
		t.Fatal(err)
	}
	w.runtimes = answering(target)
	var (
		mu     sync.Mutex
		probed []string
	)
	probe := inv.Discovery.Probe
	inv.Discovery.Probe = func(ctx context.Context, endpoint string) (Runtime, error) {
		mu.Lock()
		probed = append(probed, endpoint)
		mu.Unlock()
		return probe(ctx, endpoint)
	}

	for _, tc := range []struct {
		instance string
		want     []string
	}{
		{"", []string{target.APIURL, other.APIURL}},
		{target.InstanceID, []string{target.APIURL}},
	} {
		probed = nil
		if _, err := inv.findReportRun(context.Background(), "run-1", tc.instance); err != nil {
			t.Fatal(err)
		}
		slices.Sort(probed)
		if !slices.Equal(probed, tc.want) {
			t.Errorf("instance %q: probed %v, want %v", tc.instance, probed, tc.want)
		}
	}
}

// A lost launch whose process published its record later is kept while the process runs, listed or not, and is
// forgotten seven days after the exit the host proves, also when the process removed its record on the way out.
func TestLostLaunchWhoseProcessWasFoundIsKeptUntilItsExit(t *testing.T) {
	for _, tc := range []struct{ listed, recordStays bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("listed=%v record stays=%v", tc.listed, tc.recordStays), func(t *testing.T) {
			w := &fakeWorld{markers: map[int]string{100: "m1"}}
			inv, h, regDir := newInventory(t, w)
			if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
				t.Fatal(err)
			}
			id := LaunchID("req")
			if _, err := h.UpdateReceipt(id, now0, func(r *Receipt) { r.State = StateLost }); err != nil {
				t.Fatal(err)
			}
			rec := publish(t, regDir, ofLaunch("req"))
			w.runtimes = answering(rec)
			if tc.listed {
				if _, err := inv.List(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			exitAt := now0.Add(30 * 24 * time.Hour)
			l := NewLauncher(LauncherConfig{Host: h, Discovery: inv.Discovery, Now: func() time.Time { return exitAt }})
			defer l.Close()
			forget := func(now time.Time) []string {
				t.Helper()
				pruned, err := l.forgetEnded(context.Background(), now)
				if err != nil {
					t.Fatal(err)
				}
				return pruned
			}

			if pruned := forget(exitAt); len(pruned) != 0 {
				t.Fatalf("pruned %v while the process runs", pruned)
			}
			if r, _ := h.Receipt(id); r.State != StateLost || r.PID != 100 || r.ended() {
				t.Fatalf("receipt %+v, want the lost launch bound to its running process", r)
			}
			w.markers, w.runtimes = nil, nil
			if !tc.recordStays {
				if err := runregistry.Remove(regDir, rec.InstanceID); err != nil {
					t.Fatal(err)
				}
			}
			if pruned := forget(exitAt); len(pruned) != 0 {
				t.Fatalf("pruned %v at the exit, want it kept for seven days", pruned)
			}
			if r, _ := h.Receipt(id); !r.ProcessGone || !r.EndedAt.Equal(exitAt) {
				t.Fatalf("receipt %+v, want the exit proven at %v", r, exitAt)
			}
			if pruned := forget(exitAt.Add(endedLaunchKept + time.Minute)); !slices.Equal(pruned, []string{id}) {
				t.Errorf("pruned %v seven days after the exit, want %s", pruned, id)
			}
		})
	}
}

// A container silent when its host-side process exited, which answers later, undoes that end: the launch, a failed
// one holding its slot again, stays while the container runs, and the seven days count from when it is seen gone.
func TestContainerThatAnswersAfterItsEndIsKeptUntilItsExit(t *testing.T) {
	for _, tc := range []struct{ from, ended string }{{StateReady, StateExited}, {StateStarting, StateFailed}} {
		t.Run(tc.from, func(t *testing.T) {
			w := &fakeWorld{markers: map[int]string{100: "m1"}}
			inv, h, regDir := newInventory(t, w)
			if _, _, err := h.CreateReceipt("req", baseParams, LaunchIdentity{}, now0); err != nil {
				t.Fatal(err)
			}
			id := LaunchID("req")
			if _, err := h.UpdateReceipt(id, now0, func(r *Receipt) { r.State, r.PID, r.ProcessStart = tc.from, 100, "m1" }); err != nil {
				t.Fatal(err)
			}
			rec := publish(t, regDir, func(r *runregistry.Record) { ofLaunch("req")(r); r.Docker = true })
			clock := now0
			l := NewLauncher(LauncherConfig{Host: h, Discovery: inv.Discovery, Now: func() time.Time { return clock }})
			defer l.Close()
			forget := func() []string {
				t.Helper()
				pruned, err := l.forgetEnded(context.Background(), clock)
				if err != nil {
					t.Fatal(err)
				}
				return pruned
			}

			// The host-side process exits while the container is silent.
			w.markers = nil
			l.reaped(id, 0, nil)
			if r, _ := h.Receipt(id); r.State != tc.ended || !r.ProcessGone {
				t.Fatalf("receipt %+v, want the launch ended when its host-side process exited", r)
			}

			w.runtimes = answering(rec)
			for _, after := range []time.Duration{time.Hour, endedLaunchKept + time.Hour} {
				clock = now0.Add(after)
				if pruned := forget(); len(pruned) != 0 {
					t.Fatalf("pruned %v while the container answers", pruned)
				}
				r, _ := h.Receipt(id)
				if r.ended() || r.Outcome != "" || r.holdsRuntime() != (tc.ended == StateFailed) {
					t.Fatalf("receipt %+v, want the end and its outcome undone while the container answers", r)
				}
			}

			w.runtimes = nil
			exitAt := clock
			if pruned := forget(); len(pruned) != 0 {
				t.Fatalf("pruned %v when the container was seen gone, want it kept for seven days", pruned)
			}
			if r, _ := h.Receipt(id); !r.ProcessGone || !r.EndedAt.Equal(exitAt) || r.State != tc.ended {
				t.Fatalf("receipt %+v, want the end proven again at %v", r, exitAt)
			}
			clock = exitAt.Add(endedLaunchKept + time.Minute)
			if pruned := forget(); !slices.Equal(pruned, []string{id}) {
				t.Errorf("pruned %v seven days after the container was gone, want %s", pruned, id)
			}
		})
	}
}

// exitedLongAgo records a launch of requestID that ended long before now0 and the record its process, pid 100, left.
func exitedLongAgo(t *testing.T, h *Host, regDir, requestID string) (Receipt, runregistry.Record) {
	t.Helper()
	id := endLaunch(t, h, requestID, now0.Add(-30*24*time.Hour), func(r *Receipt) {
		exitedLaunch(r)
		r.PID, r.ProcessStart, r.RunID = 100, "m1", "run-1"
	})
	r, err := h.Receipt(id)
	if err != nil {
		t.Fatal(err)
	}
	rec := publish(t, regDir, func(rec *runregistry.Record) {
		rec.LaunchID, rec.InstanceID = id, r.InstanceID
		rec.RunID, rec.PreviousRunIDs = "run-2", []string{"run-1"}
	})
	return r, rec
}

// forget removes the launch's record and prunes the launch, as another listing and the retention ticker do; again,
// when set, then reuses its request_id for a new launch, whose receipt is returned.
func forget(t *testing.T, h *Host, regDir string, r Receipt, again bool) Receipt {
	t.Helper()
	if err := runregistry.Remove(regDir, r.InstanceID); err != nil {
		t.Fatal(err)
	}
	if pruned, err := h.pruneEndedLaunches(now0); err != nil || !slices.Equal(pruned, []string{r.LaunchID}) {
		t.Fatalf("pruned %v, %v", pruned, err)
	}
	if !again {
		return Receipt{}
	}
	fresh, created, err := h.CreateReceipt(r.RequestID, baseParams, LaunchIdentity{}, now0)
	if err != nil || !created {
		t.Fatalf("a new launch: %v %v", created, err)
	}
	return fresh
}

// A listing rechecks the record of a launch that ended long ago while the host forgets that launch and a new launch
// takes its request_id: the new launch's process is another instance, so its record survives the recheck.
func TestRecheckOfAForgottenLaunchLeavesTheNewLaunchsRecord(t *testing.T) {
	w := &fakeWorld{markers: map[int]string{200: "m2"}} // the old process, pid 100, is gone
	inv, h, regDir := newInventory(t, w)
	r, oldRec := exitedLongAgo(t, h, regDir, "req")
	var probes atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	inv.Discovery.Probe = func(_ context.Context, endpoint string) (Runtime, error) {
		// The listing's look, then the recheck before the record goes: the recheck is held.
		if endpoint == oldRec.APIURL && probes.Add(1) == 2 {
			close(entered)
			<-release
		}
		return Runtime{}, errors.New("connection refused")
	}
	listed := make(chan error, 1)
	go func() { _, err := inv.List(context.Background()); listed <- err }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the listing never rechecked the record")
	}
	fresh := forget(t, h, regDir, r, true)
	newRec := publish(t, regDir, func(rec *runregistry.Record) {
		rec.LaunchID, rec.InstanceID, rec.PID, rec.ProcessStart = fresh.LaunchID, fresh.InstanceID, 200, "m2"
		rec.APIURL = "http://127.0.0.1:9002"
	})
	close(release)
	if err := <-listed; err != nil {
		t.Fatal(err)
	}

	records, err := runregistry.List(regDir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(records, func(rec runregistry.Record) bool { return sameRecord(rec, newRec) }) {
		t.Errorf("registry %+v lost the record of the new launch", records)
	}
	if got, _ := h.Receipt(fresh.LaunchID); !reflect.DeepEqual(got, fresh) {
		t.Errorf("the new launch's receipt changed: %+v, want %+v", got, fresh)
	}
}

// What a probe saw of a launch the host forgot while it waited, or whose request_id a new launch took, is of a
// process the host no longer owns: the listing still succeeds and the new launch's receipt is left alone.
func TestProbeOfAForgottenLaunchChangesNoReceipt(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprintf("reused=%v", again), func(t *testing.T) {
			w := &fakeWorld{markers: map[int]string{100: "m1"}}
			inv, h, regDir := newInventory(t, w)
			r, rec := exitedLongAgo(t, h, regDir, "req")
			entered, release := make(chan struct{}), make(chan struct{})
			inv.Discovery.Probe = func(context.Context, string) (Runtime, error) {
				close(entered)
				<-release
				return Runtime{ProtocolVersion: 1, RunID: "run-2", InstanceID: rec.InstanceID}, nil
			}
			type listing struct {
				views []RunView
				err   error
			}
			listed := make(chan listing, 1)
			go func() {
				views, err := inv.List(context.Background())
				listed <- listing{views, err}
			}()
			<-entered
			forget(t, h, regDir, r, again)
			before, _ := h.Receipt(r.LaunchID)
			close(release)

			got := <-listed
			if got.err != nil {
				t.Fatalf("listing: %v", got.err)
			}
			for _, v := range got.views {
				if v.InstanceID == rec.InstanceID && v.Launch != nil && v.Launch.CreatedAt.Equal(r.CreatedAt) {
					t.Errorf("view %+v still shows the forgotten launch", v)
				}
			}
			after, err := h.Receipt(r.LaunchID)
			if again && (err != nil || !reflect.DeepEqual(after, before)) {
				t.Errorf("the new launch's receipt changed: %+v, %v; want %+v", after, err, before)
			}
			if !again && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("receipt %+v, %v; want none", after, err)
			}
		})
	}
}

// Saving what a recheck observed skips a launch forgotten, or replaced by a new launch, since its receipt was read.
func TestKeepObservedSkipsAForgottenLaunch(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprintf("reused=%v", again), func(t *testing.T) {
			w := &fakeWorld{markers: map[int]string{100: "m1"}}
			inv, h, regDir := newInventory(t, w)
			r, rec := exitedLongAgo(t, h, regDir, "req")
			forget(t, h, regDir, r, again)
			before, _ := h.Receipt(r.LaunchID)

			if err := inv.keepObserved(Observation{Record: rec, Liveness: LiveExited}, []Receipt{r}, nil); err != nil {
				t.Fatalf("keepObserved: %v", err)
			}
			after, err := h.Receipt(r.LaunchID)
			if again && (err != nil || !reflect.DeepEqual(after, before)) {
				t.Errorf("the new launch's receipt changed: %+v, %v; want %+v", after, err, before)
			}
			if !again && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("receipt %+v, %v; want none", after, err)
			}
		})
	}
}
