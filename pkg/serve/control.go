package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/runstop"
	"github.com/akopichin/afm/pkg/runregistry"
)

const (
	// A healthy stop is never killed: the grace is the stop time the run bounds itself with.
	defaultStopGrace = runstop.Interrupted
	stopPollEvery    = 100 * time.Millisecond
	killWait         = 2 * time.Second

	ActionCancel  = "cancel"
	ActionRelease = "release"

	StopStopped     = "stopped"
	StopKilled      = "killed"
	StopStopPending = "stop_pending"
)

// A variable so tests can describe the process table.
var processStart = runregistry.ProcessStart

// Attached runs are never signalled.
var ErrNotManaged = errors.New("the run is attached, not started by this host; the host never signals it")

// A Docker run whose host afm is gone: there is no process left to signal.
var ErrOrphanedContainer = errors.New("the run's afm process is gone and only its Docker container still runs; " +
	"the host cannot stop it: stop the container by hand (docker ps, docker stop)")

type PreconditionError struct {
	Action    string
	RunStatus string
}

func (e *PreconditionError) Error() string {
	if e.Action == ActionCancel {
		return fmt.Sprintf("cancel needs an active workflow but the run is %s; use release for a finished run that is still held", e.RunStatus)
	}
	return fmt.Sprintf("release needs a finished workflow but the run is %s; use cancel to stop it", e.RunStatus)
}

type ControlResult struct {
	Action string `json:"action"`
	RunID  string `json:"run_id"`
	// stopped, killed, or stop_pending for a Docker run still running after the grace.
	State string `json:"state"`
}

type runResolver interface {
	Resolve(ctx context.Context, runID string) (RunView, error)
}

type statusReader interface {
	Status(ctx context.Context, v RunView) (ChildStatus, json.RawMessage, error)
}

// Controller interrupts managed runs; a native run that ignores it is killed after the grace, a Docker run never.
type Controller struct {
	Host   *Host
	Runs   runResolver
	Status statusReader
	// Checks identity right before a signal; nil means ProbeRuntime.
	Probe func(ctx context.Context, endpoint string) (Runtime, error)
	// Signals a process whose start marker matches; nil means signalProcess.
	Signal func(pid int, marker string, sig syscall.Signal) error
	// nil reads the process table.
	Alive func(pid int, marker string) bool
	// Zero means runstop.Interrupted.
	Grace        time.Duration
	Now          func() time.Time
	ReleaseAfter time.Duration

	mu            sync.Mutex
	finishedSince map[string]time.Time
}

func (c *Controller) Cancel(ctx context.Context, runID string) (ControlResult, error) {
	return c.stop(ctx, runID, ActionCancel)
}

func (c *Controller) Release(ctx context.Context, runID string) (ControlResult, error) {
	return c.stop(ctx, runID, ActionRelease)
}

func (c *Controller) stop(ctx context.Context, runID, action string) (ControlResult, error) {
	v, err := c.Runs.Resolve(ctx, runID)
	if err != nil {
		return ControlResult{}, err
	}
	if v.Ownership != OwnershipManaged {
		return ControlResult{}, ErrNotManaged
	}
	if v.Liveness == LiveActiveOrphaned {
		return ControlResult{}, ErrOrphanedContainer
	}
	st, _, err := c.Status.Status(ctx, v)
	if err != nil {
		return ControlResult{}, err
	}
	if finished := runFinished(st.RunStatus); finished != (action == ActionRelease) {
		return ControlResult{}, &PreconditionError{Action: action, RunStatus: st.RunStatus}
	}
	if err := c.verifyIdentity(ctx, v); err != nil {
		return ControlResult{}, err
	}
	if action == ActionCancel && c.Host != nil && v.Launch != nil {
		receipt, err := c.Host.UpdateReceipt(v.Launch.LaunchID, time.Now(), func(r *Receipt) {
			if r.RunID == runID && !r.ProcessGone {
				r.CancelRequestedRunID = runID
			}
		})
		if err != nil {
			return ControlResult{}, err
		}
		if receipt.RunID != runID {
			return ControlResult{}, &RunChangedError{CurrentRunID: receipt.RunID}
		}
		if receipt.ProcessGone {
			return ControlResult{}, &RunUnavailableError{RunID: runID, Liveness: LiveExited}
		}
		if err := c.verifyIdentity(ctx, v); err != nil {
			return ControlResult{}, err
		}
	}
	// A started stop must reach its end, whatever happens to the request.
	return c.interruptAndWait(v, action)
}

func runFinished(status string) bool {
	return slices.Contains([]string{string(state.RunStatusFinished), string(state.RunStatusFailed), string(state.RunStatusInterrupted)}, status)
}

// A repeat that moved on since the status was read must not be stopped under the old run id.
func (c *Controller) verifyIdentity(ctx context.Context, v RunView) error {
	probe := c.Probe
	if probe == nil {
		probe = ProbeRuntime
	}
	rt, err := probe(ctx, v.Endpoint)
	if err != nil {
		return remoteFailure("verify the run", err)
	}
	if rt.InstanceID != v.InstanceID {
		return fmt.Errorf("verify the run: %w", errIdentityChanged)
	}
	if rt.RunID != v.RunID {
		return &RunChangedError{CurrentRunID: rt.RunID}
	}
	return nil
}

func (c *Controller) interruptAndWait(v RunView, action string) (ControlResult, error) {
	result := ControlResult{Action: action, RunID: v.RunID}
	if err := c.signal(v, syscall.SIGINT); err != nil {
		return result, err
	}
	grace := c.Grace
	if grace == 0 {
		grace = defaultStopGrace
	}
	if c.waitGone(v, grace) {
		result.State = StopStopped
		return result, nil
	}
	if v.Docker {
		result.State = StopStopPending
		return result, nil
	}
	// signal checks the marker again, so a reused PID is not killed.
	if err := c.signal(v, syscall.SIGKILL); err != nil {
		if !c.alive(v) {
			result.State = StopStopped
			return result, nil
		}
		return result, err
	}
	c.waitGone(v, killWait)
	result.State = StopKilled
	return result, nil
}

func (c *Controller) signal(v RunView, sig syscall.Signal) error {
	send := c.Signal
	if send == nil {
		send = signalProcess
	}
	return send(v.PID, v.ProcessStart, sig)
}

func (c *Controller) alive(v RunView) bool {
	if c.Alive != nil {
		return c.Alive(v.PID, v.ProcessStart)
	}
	marker, err := processStart(v.PID)
	return err == nil && marker == v.ProcessStart
}

func (c *Controller) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Controller) waitGone(v RunView, limit time.Duration) bool {
	deadline := c.now().Add(limit)
	for c.alive(v) {
		if !c.now().Before(deadline) {
			return false
		}
		time.Sleep(stopPollEvery)
	}
	return true
}

// Time counts only while every sweep saw the run finished: a host that was away releases nothing on stale evidence.
func (c *Controller) Sweep(ctx context.Context, views []RunView) []string {
	if c.ReleaseAfter <= 0 {
		return nil
	}
	now := c.now()
	seen := map[string]bool{}
	var released []string
	for _, v := range views {
		if v.Ownership != OwnershipManaged || v.Liveness != LiveActive {
			continue
		}
		key := v.InstanceID + "/" + v.RunID
		st, _, err := c.Status.Status(ctx, v)
		if err != nil || !runFinished(st.RunStatus) {
			continue
		}
		seen[key] = true
		c.mu.Lock()
		if c.finishedSince == nil {
			c.finishedSince = map[string]time.Time{}
		}
		since, ok := c.finishedSince[key]
		if !ok {
			since = now
			c.finishedSince[key] = since
		}
		c.mu.Unlock()
		if now.Sub(since) < c.ReleaseAfter {
			continue
		}
		if _, err := c.Release(ctx, v.RunID); err == nil {
			released = append(released, v.RunID)
		}
	}
	c.mu.Lock()
	for key := range c.finishedSince {
		if !seen[key] {
			delete(c.finishedSince, key)
		}
	}
	c.mu.Unlock()
	return released
}
