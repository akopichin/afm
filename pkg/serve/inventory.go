package serve

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/akopichin/afm/pkg/runregistry"
)

// The host signals only what it started, forwards also to attached or identity-proven runs, and only lists the rest.
type Ownership string

const (
	OwnershipManaged    Ownership = "managed"
	OwnershipAttached   Ownership = "attached"
	OwnershipDiscovered Ownership = "discovered"
)

// A record or attached endpoint with its verdict, or a launch without a process yet.
type RunView struct {
	RunID          string
	PreviousRunIDs []string
	InstanceID     string
	Endpoint       string
	Ownership      Ownership
	Liveness       Liveness
	Mode           string
	Docker         bool
	Ready          bool
	Project        runregistry.Project
	RunsDir        string
	PID            int
	// Control checks it before every signal.
	ProcessStart string
	Launch       *Receipt
}

var (
	ErrRunNotFound = errors.New("no such run")
	ErrNotOwned    = errors.New("the run was discovered but not attached; attach it first")
)

// run_id named an earlier run of a process that moved on.
type RunChangedError struct{ CurrentRunID string }

func (e *RunChangedError) Error() string {
	return fmt.Sprintf("the run changed; the process now serves %s", e.CurrentRunID)
}

type RunUnavailableError struct {
	RunID    string
	Liveness Liveness
}

func (e *RunUnavailableError) Error() string {
	return fmt.Sprintf("run %s is %s", e.RunID, e.Liveness)
}

// Hung runs cost one probe timeout, not one each.
const maxParallelProbes = 8

type Inventory struct {
	Host      *Host
	Discovery *Discovery
	Now       func() time.Time
}

// Launches first, in acceptance order. What a record or endpoint says is saved before it is shown: it may vanish.
func (inv *Inventory) List(ctx context.Context) ([]RunView, error) {
	return inv.listFor(ctx, runQuery{})
}

// Limits probes to processes that may serve RunID, so a silent one delays only its own runs; zero asks all.
type runQuery struct {
	RunID string
	// Reads only files: also skips record-less attachments not naming RunID, and with InstanceID all others.
	Report     bool
	InstanceID string
}

func (q runQuery) asks(rec runregistry.Record, r *Receipt, a *Attached) bool {
	switch {
	case q.RunID == "":
		return true
	case q.InstanceID != "" && rec.InstanceID != q.InstanceID:
		return false
	}
	return mayServe(q.RunID, rec, r, a)
}

// Only its answer reveals an unseen repeat cycle, so a forwarded call asks every record-less attachment.
func (q runQuery) asksAttached(a Attached) bool {
	if q.RunID == "" || !q.Report {
		return true
	}
	return (q.InstanceID == "" || a.InstanceID == q.InstanceID) && a.binding().names(q.RunID)
}

func (inv *Inventory) listFor(ctx context.Context, q runQuery) ([]RunView, error) {
	// Read before the probes, so a slow probe cannot move a binding back.
	receipts, err := inv.Host.Receipts()
	if err != nil {
		return nil, err
	}
	attached, err := inv.Host.LoadAttached()
	if err != nil {
		return nil, err
	}
	records, err := runregistry.List(inv.Discovery.RegistryDir)
	if err != nil {
		return nil, err
	}
	// One look per view, in the order shown; the looks probe side by side.
	var looks []func() (RunView, error)
	seenLaunch := map[string]bool{}
	seenInstance := map[string]bool{}
	for _, rec := range records {
		seenInstance[rec.InstanceID] = true
		r := receiptFor(receipts, rec.LaunchID)
		if r != nil && !recordOfLaunch(*r, rec) {
			r = nil
		}
		a := attachedFor(attached, rec.InstanceID)
		if r != nil {
			seenLaunch[r.LaunchID] = true
		}
		if !q.asks(rec, r, a) {
			continue
		}
		looks = append(looks, func() (RunView, error) { return inv.recordView(ctx, rec, r, a, receipts, attached) })
	}
	for i := range receipts {
		if !seenLaunch[receipts[i].LaunchID] {
			looks = append(looks, func() (RunView, error) { return launchOnlyView(&receipts[i]), nil })
		}
	}
	for _, a := range attached {
		if (a.InstanceID == "" || !seenInstance[a.InstanceID]) && q.asksAttached(a) {
			looks = append(looks, func() (RunView, error) { return inv.attachedView(ctx, a) })
		}
	}
	views := make([]RunView, len(looks))
	errs := make([]error, len(looks))
	inParallel(len(looks), func(i int) { views[i], errs[i] = looks[i]() })
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return views, nil
}

// receipts and attached are what the host knew before it observed.
func (inv *Inventory) recordView(ctx context.Context, rec runregistry.Record, r *Receipt, a *Attached, receipts []Receipt, attached []Attached) (RunView, error) {
	obs := inv.Discovery.Classify(ctx, rec)
	view := viewOf(obs)
	if r != nil {
		bound, owned, err := inv.bindLaunch(*r, obs)
		if err != nil {
			return RunView{}, err
		}
		if owned {
			view.Ownership, view.Launch = OwnershipManaged, &bound
			view.RunID, view.PreviousRunIDs, view.RunsDir = bound.RunID, bound.PreviousRunIDs, bound.RunsDir
		}
	} else if a != nil {
		bound, err := inv.rebind(*a, a.RunID, recordBinding(obs.Record, obs.Runtime))
		if err != nil {
			return RunView{}, err
		}
		view.Ownership = OwnershipAttached
		view.RunID, view.PreviousRunIDs, view.RunsDir = bound.RunID, bound.PreviousRunIDs, bound.RunsDir
	}
	// A failed reap leaves the record for the next look.
	_, _ = inv.Discovery.Reap(ctx, obs, func(again Observation) error { return inv.keepObserved(again, receipts, attached) })
	return view, nil
}

func inParallel(n int, fn func(i int)) {
	slots := make(chan struct{}, maxParallelProbes)
	var wg sync.WaitGroup
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(i)
		})
	}
	wg.Wait()
}

// What the host saved may have moved past the record.
func mayServe(runID string, rec runregistry.Record, r *Receipt, a *Attached) bool {
	return recordBinding(rec, nil).names(runID) || (r != nil && r.binding().names(runID)) || (a != nil && a.binding().names(runID))
}

// receipts and attached are what the host knew before it observed.
func (inv *Inventory) keepObserved(obs Observation, receipts []Receipt, attached []Attached) error {
	rec := obs.Record
	if r := receiptFor(receipts, rec.LaunchID); r != nil && recordOfLaunch(*r, rec) {
		_, _, err := inv.bindLaunch(*r, obs)
		return err
	}
	if cur := attachedFor(attached, rec.InstanceID); cur != nil {
		_, err := inv.rebind(*cur, cur.RunID, recordBinding(rec, obs.Runtime))
		return err
	}
	return nil
}

// owned is false when the host forgot the launch or a new one took its request_id.
func (inv *Inventory) bindLaunch(r Receipt, obs Observation) (bound Receipt, owned bool, err error) {
	bound, err = inv.Host.UpdateReceipt(r.LaunchID, inv.Now(), func(cur *Receipt) {
		if cur.sameLaunch(r) {
			cur.bindRecord(obs.Record, obs.Runtime, r.RunID)
		}
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Receipt{}, false, nil
	case err != nil:
		return Receipt{}, false, err
	}
	return bound, bound.sameLaunch(r), nil
}

func attachedFor(list []Attached, instanceID string) *Attached {
	if instanceID == "" {
		return nil
	}
	for i := range list {
		if list[i].InstanceID == instanceID {
			return &list[i]
		}
	}
	return nil
}

// A failed write is returned: a view must not show history the host did not keep.
func (inv *Inventory) rebind(a Attached, based string, observed runBinding) (runBinding, error) {
	var bound runBinding
	err := inv.Host.UpdateAttached(func(list []Attached) []Attached {
		if cur := attachedFor(list, a.InstanceID); cur != nil {
			bound = mergeRunBinding(cur.binding(), based, observed)
			cur.setBinding(bound)
		}
		return list
	})
	return bound, err
}

// A live owned match wins: a dead process may name the run too. An earlier run of a process yields run_changed.
func (inv *Inventory) Resolve(ctx context.Context, runID string) (RunView, error) {
	views, err := inv.listFor(ctx, runQuery{RunID: runID})
	if err != nil {
		return RunView{}, err
	}
	var refusal error
	for _, v := range views {
		if v.RunID != runID {
			continue
		}
		err := refusalOf(v)
		if err == nil {
			return v, nil
		}
		if refusal == nil {
			refusal = err
		}
	}
	if refusal != nil {
		return RunView{}, refusal
	}
	for _, v := range views {
		if v.Ownership != OwnershipDiscovered && slices.Contains(v.PreviousRunIDs, runID) {
			return RunView{}, &RunChangedError{CurrentRunID: v.RunID}
		}
	}
	return RunView{}, ErrRunNotFound
}

// Liveness comes first: a forged or stale record must be refused as untrusted, not as "attach it".
func refusalOf(v RunView) error {
	switch {
	case v.Liveness != LiveActive && v.Liveness != LiveActiveOrphaned:
		return &RunUnavailableError{RunID: v.RunID, Liveness: v.Liveness}
	case v.Ownership == OwnershipDiscovered:
		return ErrNotOwned
	}
	return nil
}

// Reads only files, so probes only processes the host's records name for runID, and instanceID if set.
func (inv *Inventory) findReportRun(ctx context.Context, runID, instanceID string) (RunView, error) {
	// An empty run_id would ask every process.
	if !namePattern.MatchString(runID) {
		return RunView{}, ErrRunNotFound
	}
	views, err := inv.listFor(ctx, runQuery{RunID: runID, Report: true, InstanceID: instanceID})
	if err != nil {
		return RunView{}, err
	}
	for _, v := range views {
		if instanceID != "" && v.InstanceID != instanceID {
			continue
		}
		if v.Ownership != OwnershipDiscovered && (v.RunID == runID || slices.Contains(v.PreviousRunIDs, runID)) {
			return v, nil
		}
	}
	return RunView{}, ErrRunNotFound
}

func viewOf(obs Observation) RunView {
	rec := obs.Record
	v := RunView{
		RunID: rec.RunID, PreviousRunIDs: rec.PreviousRunIDs, InstanceID: rec.InstanceID, Endpoint: rec.APIURL,
		Ownership: OwnershipDiscovered, Liveness: obs.Liveness, Mode: rec.Mode, Docker: rec.Docker, Ready: rec.Ready,
		Project: rec.Project, RunsDir: rec.RunsDir, PID: rec.PID, ProcessStart: rec.ProcessStart,
	}
	// The record is only as fresh as its last write.
	if obs.Runtime != nil {
		v.RunID, v.Mode, v.Ready = obs.Runtime.RunID, obs.Runtime.Mode, obs.Runtime.Ready
		if rec.RunID != "" && rec.RunID != v.RunID {
			v.PreviousRunIDs = append(slices.Clone(rec.PreviousRunIDs), rec.RunID)
		}
		// An identity-proven manual run is listed as attached, unrecorded; a launch belongs to the host with its receipt.
		if rec.LaunchID == "" {
			v.Ownership = OwnershipAttached
		}
	}
	return v
}

func launchOnlyView(r *Receipt) RunView {
	return RunView{
		RunID: r.RunID, PreviousRunIDs: r.PreviousRunIDs, InstanceID: r.InstanceID, Ownership: OwnershipManaged, Mode: r.Params.Mode,
		RunsDir: r.RunsDir, PID: r.PID, ProcessStart: r.ProcessStart, Launch: r,
	}
}

func receiptFor(receipts []Receipt, launchID string) *Receipt {
	if launchID == "" {
		return nil
	}
	for i := range receipts {
		if receipts[i].LaunchID == launchID {
			return &receipts[i]
		}
	}
	return nil
}

func (inv *Inventory) attachedView(ctx context.Context, a Attached) (RunView, error) {
	v := RunView{
		RunID: a.RunID, PreviousRunIDs: a.PreviousRunIDs, InstanceID: a.InstanceID, Endpoint: a.Endpoint,
		Ownership: OwnershipAttached, RunsDir: a.RunsDir,
	}
	rt, err := inv.Discovery.probeEndpoint(ctx, a.Endpoint)
	switch {
	case err != nil:
		v.Liveness = LiveUnreachable
	case a.InstanceID != "" && rt.InstanceID != a.InstanceID, a.InstanceID == "" && rt.RunID != a.RunID:
		// Without an instance id another run on the port is a stranger.
		v.Liveness = LiveIdentityMismatch
	default:
		v.Liveness, v.Mode, v.Ready = LiveActive, rt.Mode, rt.Ready
		if a.InstanceID != "" && rt.RunID != "" && rt.RunID != a.RunID {
			bound, err := inv.rebind(a, a.RunID, runBinding{RunID: rt.RunID, Live: true})
			if err != nil {
				return RunView{}, err
			}
			v.RunID, v.PreviousRunIDs, v.RunsDir = bound.RunID, bound.PreviousRunIDs, bound.RunsDir
		}
	}
	return v, nil
}

// The process is only remembered, never started or signalled; re-attaching keeps the earlier runs.
func (inv *Inventory) Attach(ctx context.Context, endpoint string) (Attached, error) {
	u, err := ParseLoopbackURL(endpoint)
	if err != nil {
		return Attached{}, err
	}
	base := (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
	// Read before the probe, so a racing reattach can't move the binding back.
	before, err := inv.Host.LoadAttached()
	if err != nil {
		return Attached{}, err
	}
	records, _ := runregistry.List(inv.Discovery.RegistryDir) // only adds history; unreadable means none
	rt, err := inv.Discovery.probeEndpoint(ctx, base)
	if err != nil {
		return Attached{}, fmt.Errorf("attach %s: %w", base, err)
	}
	if rt.RunID == "" {
		return Attached{}, fmt.Errorf("attach %s: the process serves no run", base)
	}
	entry := Attached{Endpoint: base, RunID: rt.RunID, InstanceID: rt.InstanceID, AttachedAt: inv.Now()}
	var based string
	if a := attachedFor(before, entry.InstanceID); a != nil {
		based = a.RunID
	}
	observed := runBinding{RunID: rt.RunID, Live: true}
	for _, rec := range records {
		if rt.InstanceID != "" && rec.InstanceID == rt.InstanceID {
			observed = recordBinding(rec, &rt)
		}
	}
	err = inv.Host.UpdateAttached(func(list []Attached) []Attached {
		var saved runBinding
		for _, old := range list {
			// Without an instance id the endpoint may serve an unrelated run: nothing is carried over.
			if entry.InstanceID != "" && sameAttachment(old, entry) {
				saved = old.binding()
			}
		}
		entry.setBinding(mergeRunBinding(saved, based, observed))
		list = slices.DeleteFunc(list, func(a Attached) bool { return sameAttachment(a, entry) })
		return append(list, entry)
	})
	if err != nil {
		return Attached{}, err
	}
	return entry, nil
}

func sameAttachment(a, b Attached) bool {
	if a.InstanceID != "" || b.InstanceID != "" {
		return a.InstanceID == b.InstanceID
	}
	return a.Endpoint == b.Endpoint
}
