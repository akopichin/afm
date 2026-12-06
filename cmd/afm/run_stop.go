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

// stopPeriods are the two periods of a stop; tests pass shorter ones.
type stopPeriods struct {
	unrequested time.Duration // no Ctrl+C yet
	requested   time.Duration // Ctrl+C came before or during the stop
}

// of is the period that applies now.
func (p stopPeriods) of(signal context.Context) time.Duration {
	if signal.Err() != nil {
		return p.requested
	}
	return p.unrequested
}

// stoppableRun is the part of engine.Run that a stop drives.
type stoppableRun interface {
	Shutdown(ctx context.Context) error
	Close() error
}

// stopRun ends a pass after Open: it drains the run while the server is still up, then stops the server, then
// closes the run. signal ends on the owner's Ctrl+C. The lines on out explain every error it returns: a run that
// is not drained after one retry loses its server without waiting, and Close keeps its journals open if work runs.
func stopRun(signal context.Context, run stoppableRun, stopServer func(context.Context) error, periods stopPeriods, out io.Writer) error {
	drainErr := drainRun(signal, run, periods, out)
	if drainErr == nil {
		serverErr := stopServer(context.Background())
		reportStopError(out, "server shutdown", serverErr)
		closeErr := run.Close()
		reportStopError(out, "close", closeErr)
		return errors.Join(serverErr, closeErr)
	}
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s; stopping without a drain\n", notFinished(drainErr))
	// An expired context closes the listener and leaves the requests of the stuck work to the process exit.
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	_ = stopServer(expired)
	closeErr := run.Close()
	reportStopError(out, "close", closeErr)
	return errors.Join(drainErr, closeErr)
}

// drainRun calls Shutdown at most twice; the server stays up meanwhile, since a worker may need it to finish. A
// Ctrl+C cuts the attempt it comes in at once (the engine then interrupts the Assistant's turn), and the retry
// after it waits the short period.
func drainRun(signal context.Context, run stoppableRun, periods stopPeriods, out io.Writer) error {
	first, cancel := context.WithTimeout(signal, periods.of(signal))
	err := run.Shutdown(first)
	cancel()
	if !errors.Is(err, engine.ErrNotDrained) {
		return err
	}

	period := periods.of(signal)
	retryBase, hint := signal, " (Ctrl+C stops waiting)"
	if signal.Err() != nil {
		// The Ctrl+C that already came chose the short period; it does not end the retry.
		retryBase, hint = context.WithoutCancel(signal), ""
	}
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s still running; waiting up to %s more%s\n", pendingWork(err), period, hint)
	retry, cancel := context.WithTimeout(retryBase, period)
	defer cancel()
	return run.Shutdown(retry)
}

// withStopError adds the stop's error to the pass's own: a run that did not stop cleanly never exits 0, and an exit
// code the run already has stays.
func withStopError(runErr, stopErr error) error {
	if stopErr == nil {
		return runErr
	}
	if runErr == nil {
		runErr = &ExitError{Code: 1, Silent: true}
	}
	return errors.Join(runErr, stopErr)
}

// serverStop is srv.Shutdown, or nothing to stop for a pass without the HTTP server.
func serverStop(srv *server.Server) func(context.Context) error {
	if srv == nil {
		return func(context.Context) error { return nil }
	}
	return srv.Shutdown
}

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
