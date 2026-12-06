package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/pkg/server"
)

// How long one Shutdown attempt may wait. Without a stop request the Assistant works through its accepted queue,
// and a turn takes minutes; once the owner pressed Ctrl+C, the process should be gone soon.
const (
	drainPeriod          = 5 * time.Minute
	requestedDrainPeriod = 30 * time.Second
)

// stopPeriods are the two periods of a stop.
type stopPeriods struct {
	unrequested time.Duration // no Ctrl+C yet
	requested   time.Duration // Ctrl+C came before or during the stop
}

// runStopPeriods are the periods of `afm run`; tests shorten them.
var runStopPeriods = stopPeriods{unrequested: drainPeriod, requested: requestedDrainPeriod}

// stoppableRun is the part of engine.Run that a stop drives.
type stoppableRun interface {
	Shutdown(ctx context.Context) error
	Close() error
}

// stoppableServer is the part of the HTTP server that a stop drives.
type stoppableServer interface {
	Shutdown(ctx context.Context) error // stops accepting and waits for the requests in flight
	Close() error                       // drops every connection at once
}

// stopRun ends a pass after Open: it drains the run while the server is still up, then stops the server, then
// closes the run. signal ends on the owner's Ctrl+C. The lines on out explain every error it returns: a run that
// is not drained when its one retry ends loses its server at once, and Close keeps its journals open if work runs.
func stopRun(signal context.Context, run stoppableRun, srv stoppableServer, periods stopPeriods, out io.Writer) error {
	unfinished, drainErr := drainRun(signal, run, periods, out)
	if drainErr == nil {
		serverErr := srv.Shutdown(context.Background())
		reportStopError(out, "server shutdown", serverErr)
		closeErr := run.Close()
		reportStopError(out, "close", closeErr)
		return errors.Join(serverErr, closeErr)
	}
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s; stopping without a drain\n", notFinished(drainErr))
	// The connections drop before Close, so no request reaches the run while Close releases it.
	_ = srv.Close()
	var lateErr error
	if unfinished != nil {
		// Shutdown and Close never overlap; the engine bounds the call the end of the retry cut short.
		lateErr = <-unfinished
	}
	closeErr := run.Close()
	reportStopError(out, "close", closeErr)
	return errors.Join(drainErr, lateErr, closeErr)
}

// drainRun gives the run one drain period and, if work is still running then, exactly one more; the server stays up
// meanwhile, since a worker may need it to finish. A Ctrl+C ends the period it comes in at once (the engine then
// interrupts the Assistant's turn), and the retry after it waits the short period.
//
// The retry's end is final: the work it announced did not finish in time, even if a Shutdown call still waiting then
// (for an interrupted Assistant turn) reports a drain later. unfinished delivers that call's result.
func drainRun(signal context.Context, run stoppableRun, periods stopPeriods, out io.Writer) (unfinished <-chan error, err error) {
	period := periods.unrequested
	if signal.Err() != nil {
		period = periods.requested
	}
	first, cancel := context.WithTimeout(signal, period)
	err = drainWithin(first, run)
	cancel()
	if !errors.Is(err, engine.ErrNotDrained) {
		return nil, err
	}

	retry, cancel, waiting := retryPeriod(signal, periods)
	defer cancel()
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s still running; %s\n", pendingWork(err), waiting)
	result := make(chan error, 1)
	go func() { result <- drainWithin(retry, run) }()
	select {
	case retryErr := <-result:
		return nil, retryErr
	case <-retry.Done():
	}
	select {
	case retryErr := <-result: // the call ended together with the retry
		return nil, retryErr
	default:
		return result, err
	}
}

// retryPeriod chooses the retry from one look at signal: before Ctrl+C the long period, which a Ctrl+C ends at once;
// after it the short period, which nothing ends sooner — the Ctrl+C that chose it is spent. waiting announces it.
func retryPeriod(signal context.Context, periods stopPeriods) (retry context.Context, cancel context.CancelFunc, waiting string) {
	if signal.Err() != nil {
		retry, cancel = context.WithTimeout(context.WithoutCancel(signal), periods.requested)
		return retry, cancel, fmt.Sprintf("waiting up to %s more", periods.requested)
	}
	retry, cancel = context.WithTimeout(signal, periods.unrequested)
	return retry, cancel, fmt.Sprintf("waiting up to %s more (Ctrl+C stops waiting)", periods.unrequested)
}

// drainWithin waits for the drain until period ends. The engine gives an interrupted Assistant turn a few seconds per
// Shutdown call and then reports it still running, before period ends; a new call waits for the turn again. So the
// period, not one call, bounds the wait, and the last call may outlast it by those seconds.
func drainWithin(period context.Context, run stoppableRun) error {
	for {
		err := run.Shutdown(period)
		if !errors.Is(err, engine.ErrNotDrained) || period.Err() != nil {
			return err
		}
	}
}

// withStopError adds the stop's error to the outcome of the passes: a run that did not stop cleanly never exits 0,
// an exit code the run already has stays, and the run's own error is printed here instead of a usage dump.
func withStopError(runErr, stopErr error, out io.Writer) error {
	if stopErr == nil {
		return runErr
	}
	var exitErr *ExitError
	if !errors.As(runErr, &exitErr) {
		if runErr != nil {
			_, _ = fmt.Fprintf(out, "afm: %s\n", singleLineRunError(runErr.Error()))
		}
		runErr = errors.Join(&ExitError{Code: 1, Silent: true}, runErr)
	}
	return errors.Join(runErr, stopErr)
}

// serverOf is the stop's view of the pass's HTTP server; a pass without one has nothing to stop.
func serverOf(srv *server.Server) stoppableServer {
	if srv == nil {
		return noServer{}
	}
	return srv
}

type noServer struct{}

func (noServer) Shutdown(context.Context) error { return nil }
func (noServer) Close() error                   { return nil }

// pendingWork names what the engine reported still running.
func pendingWork(err error) string {
	var notDrained *engine.NotDrainedError
	if errors.As(err, &notDrained) && len(notDrained.Pending) > 0 {
		return strings.Join(notDrained.Pending, ", ")
	}
	return "the run"
}

// notFinished describes a drain that failed: who did not finish, or the error that ended it.
func notFinished(err error) string {
	if errors.Is(err, engine.ErrNotDrained) {
		return pendingWork(err) + " did not finish"
	}
	return err.Error()
}

func reportStopError(out io.Writer, step string, err error) {
	if err != nil {
		_, _ = fmt.Fprintf(out, "afm: %s: %s\n", step, singleLineRunError(err.Error()))
	}
}
