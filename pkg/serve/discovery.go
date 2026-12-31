package serve

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"syscall"
	"time"

	"github.com/akopichin/afm/pkg/runregistry"
)

type Liveness string

const (
	LiveActive Liveness = "active"
	// A Docker run whose host afm is gone while its container answers.
	LiveActiveOrphaned Liveness = "active_orphaned"
	// Process alive or lease fresh, but no answer.
	LiveUnreachable Liveness = "unreachable"
	// Lease expired and nothing proves it alive or dead.
	LiveStale Liveness = "stale"
	// Process gone and endpoint silent for that instance.
	LiveExited Liveness = "exited"
	// Another instance answers: port or PID reused.
	LiveIdentityMismatch Liveness = "identity_mismatch"
)

const (
	defaultLeaseTTL     = 2 * time.Minute
	defaultReprobeDelay = time.Second
)

// Probes are fields so tests can describe any endpoint and process state.
type Discovery struct {
	RegistryDir string
	// nil means ProbeRuntime.
	Probe func(ctx context.Context, endpoint string) (Runtime, error)
	// nil means runregistry.ProcessStart.
	ProcessStart func(pid int) (string, error)
	Now          func() time.Time
	// Zero means two minutes.
	LeaseTTL time.Duration
	// Gap between two probes, so one stalled by machine sleep does not decide; zero means one second.
	ReprobeDelay time.Duration
}

type Observation struct {
	Record   runregistry.Record
	Liveness Liveness
	Runtime  *Runtime
}

type processState int

const (
	processUnknown processState = iota
	processAlive
	processGone
)

func (d *Discovery) Scan(ctx context.Context) ([]Observation, error) {
	records, err := runregistry.List(d.RegistryDir)
	if err != nil {
		return nil, err
	}
	out := make([]Observation, 0, len(records))
	for _, rec := range records {
		out = append(out, d.Classify(ctx, rec))
	}
	return out, nil
}

// A dead PID alone never proves a run gone if its endpoint answers; another instance is never taken for it.
func (d *Discovery) Classify(ctx context.Context, rec runregistry.Record) Observation {
	obs := Observation{Record: rec}
	rt, answered := d.probe(ctx, rec)
	proc := d.processState(rec)
	switch {
	case answered && rt.InstanceID != rec.InstanceID:
		obs.Liveness = LiveIdentityMismatch
	case answered:
		obs.Runtime = &rt
		obs.Liveness = LiveActive
		if rec.Docker && proc == processGone {
			obs.Liveness = LiveActiveOrphaned
		}
	case proc == processGone:
		obs.Liveness = LiveExited
	case proc == processAlive || !d.leaseExpired(rec):
		obs.Liveness = LiveUnreachable
	default:
		return d.reprobe(ctx, obs)
	}
	return obs
}

func (d *Discovery) reprobe(ctx context.Context, obs Observation) Observation {
	delay := d.ReprobeDelay
	if delay == 0 {
		delay = defaultReprobeDelay
	}
	select {
	case <-time.After(delay):
	case <-ctx.Done():
	}
	if rt, answered := d.probe(ctx, obs.Record); answered && rt.InstanceID == obs.Record.InstanceID {
		obs.Runtime = &rt
		obs.Liveness = LiveActive
		return obs
	}
	obs.Liveness = LiveStale
	return obs
}

// Re-reads and re-judges first: a replacement process rewrites the file. keep saves the observation before removal;
// a changed or unsaved record, or an ended ctx, keeps the record.
func (d *Discovery) Reap(ctx context.Context, obs Observation, keep func(Observation) error) (bool, error) {
	if obs.Liveness != LiveExited {
		return false, nil
	}
	records, err := runregistry.List(d.RegistryDir)
	if err != nil {
		return false, err
	}
	for _, rec := range records {
		if rec.InstanceID != obs.Record.InstanceID {
			continue
		}
		if !sameRecord(rec, obs.Record) {
			return false, nil
		}
		again := d.Classify(ctx, rec)
		// A probe cut short by the caller looks like a gone endpoint, so it proves no exit.
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := keep(again); err != nil {
			return false, err
		}
		if again.Liveness != LiveExited {
			return false, nil
		}
		return true, runregistry.Remove(d.RegistryDir, rec.InstanceID)
	}
	return false, nil
}

func sameRecord(a, b runregistry.Record) bool {
	return a.PID == b.PID && a.ProcessStart == b.ProcessStart && a.LaunchID == b.LaunchID && a.RunID == b.RunID &&
		a.RunsDir == b.RunsDir && slices.Equal(a.PreviousRunIDs, b.PreviousRunIDs)
}

func (d *Discovery) probe(ctx context.Context, rec runregistry.Record) (Runtime, bool) {
	if rec.APIURL == "" {
		return Runtime{}, false
	}
	rt, err := d.probeEndpoint(ctx, rec.APIURL)
	return rt, err == nil
}

func (d *Discovery) probeEndpoint(ctx context.Context, endpoint string) (Runtime, error) {
	if d.Probe == nil {
		return ProbeRuntime(ctx, endpoint)
	}
	return d.Probe(ctx, endpoint)
}

func (d *Discovery) processState(rec runregistry.Record) processState {
	start := d.ProcessStart
	if start == nil {
		start = runregistry.ProcessStart
	}
	marker, err := start(rec.PID)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH):
		return processGone
	case err != nil || rec.ProcessStart == "":
		return processUnknown
	case marker == rec.ProcessStart:
		return processAlive
	default:
		return processGone
	}
}

func (d *Discovery) leaseExpired(rec runregistry.Record) bool {
	ttl := d.LeaseTTL
	if ttl == 0 {
		ttl = defaultLeaseTTL
	}
	return d.Now().Sub(rec.UpdatedAt) > ttl
}
