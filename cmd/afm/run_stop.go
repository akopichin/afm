package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/internal/runstop"
	"github.com/akopichin/afm/pkg/server"
)

type stopPeriods struct {
	unrequested time.Duration // no Ctrl+C yet
	requested   time.Duration // Ctrl+C came before or during the stop
	server      time.Duration // the server's requests in flight after a drain
}

// Shared with a host that stops `afm run`; tests shorten them.
var runStopPeriods = stopPeriods{unrequested: runstop.DrainPeriod, requested: runstop.RequestedDrainPeriod, server: runstop.ServerStopPeriod}

type stoppableRun interface {
	Shutdown(ctx context.Context) error
	Close() error
}

type stoppableServer interface {
	Shutdown(ctx context.Context) error
	Close() error // drops every connection at once
}

// Drains with the server up, then stops the server, then closes the run. signal ends on the owner's Ctrl+C.
// Not drained after the one retry: the server is dropped at once, and Close keeps journals open if work runs.
func stopRun(signal context.Context, run stoppableRun, srv stoppableServer, periods stopPeriods, out io.Writer) error {
	late, drainErr := drainRun(signal, run, periods, out)
	if drainErr == nil {
		serverErr := stopServer(srv, periods.server)
		reportStopError(out, "server shutdown", serverErr)
		closeErr := run.Close()
		reportStopError(out, "close", closeErr)
		return errors.Join(serverErr, closeErr)
	}
	// Drop connections when the retry ends, so no request reaches the run while Close releases it.
	_ = srv.Close()
	if late != nil {
		// Shutdown and Close never overlap; the late answer is the latest news of the unfinished work.
		drainErr = afterRetry(drainErr, (<-late).err)
	}
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s; stopping without a drain\n", notFinished(drainErr))
	closeErr := run.Close()
	reportStopError(out, "close", closeErr)
	return errors.Join(drainErr, closeErr)
}

func stopServer(srv stoppableServer, period time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), period)
	defer cancel()
	err := srv.Shutdown(ctx)
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("requests still open after %s, their connections dropped: %w", period, err)
	}
	return errors.Join(err, srv.Close())
}

// Ctrl+C ends the current period at once, the first too if it came earlier. late is a Shutdown still waiting.
func drainRun(signal context.Context, run stoppableRun, periods stopPeriods, out io.Writer) (late <-chan shutdownAnswer, err error) {
	first, cancel := context.WithTimeout(signal, periods.unrequested)
	err = drainWithin(first, run)
	cancel()
	if !errors.Is(err, engine.ErrNotDrained) {
		return nil, err
	}

	retry, cancel, waiting := retryPeriod(signal, periods)
	defer cancel()
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s still running; %s\n", pendingWork(err), waiting)
	return drainUntil(retry, run, err)
}

type shutdownAnswer struct {
	err    error
	inTime bool // the call returned before the retry ended
}

// A call still waiting at the end (engine waits for an interrupted Assistant turn) is returned to answer later.
// A drain counts only if answered in time.
func drainUntil(retry context.Context, run stoppableRun, pending error) (<-chan shutdownAnswer, error) {
	for {
		answers := make(chan shutdownAnswer, 1)
		go func() {
			callErr := run.Shutdown(retry)
			answers <- shutdownAnswer{err: callErr, inTime: stillRuns(retry)}
		}()
		var answer shutdownAnswer
		select {
		case answer = <-answers:
		case <-retry.Done():
			select {
			case answer = <-answers: // the call returned together with the retry's end
			default:
				return answers, pending
			}
		}
		switch {
		case !answer.inTime:
			return nil, afterRetry(pending, answer.err)
		case errors.Is(answer.err, engine.ErrNotDrained):
			pending = answer.err
		default:
			return nil, answer.err
		}
	}
}

// The clock decides: a context's timer fires a moment after its deadline, Err still nil. Err decides a Ctrl+C.
func stillRuns(retry context.Context) bool {
	deadline, bounded := retry.Deadline()
	return retry.Err() == nil && (!bounded || time.Now().Before(deadline))
}

// A drain reported after the retry ended does not count.
func afterRetry(pending, answer error) error {
	switch {
	case errors.Is(answer, engine.ErrNotDrained):
		return answer
	case answer != nil:
		return errors.Join(pending, answer)
	default:
		return pending
	}
}

// Before Ctrl+C: the long period, which Ctrl+C ends; after it: the short one, which nothing ends sooner.
func retryPeriod(signal context.Context, periods stopPeriods) (retry context.Context, cancel context.CancelFunc, waiting string) {
	if signal.Err() != nil {
		retry, cancel = context.WithTimeout(context.WithoutCancel(signal), periods.requested)
		return retry, cancel, fmt.Sprintf("waiting up to %s more", periods.requested)
	}
	retry, cancel = context.WithTimeout(signal, periods.unrequested)
	return retry, cancel, fmt.Sprintf("waiting up to %s more (Ctrl+C stops waiting)", periods.unrequested)
}

// The engine answers "still running" after a few seconds per call, so call again until period ends.
// The last call may outlast it: a retry follows anyway.
func drainWithin(period context.Context, run stoppableRun) error {
	for {
		err := run.Shutdown(period)
		if !errors.Is(err, engine.ErrNotDrained) || period.Err() != nil {
			return err
		}
	}
}

// An unclean stop never exits 0; an existing exit code stays, and the run's error is printed without usage.
func withStopError(runErr, stopErr error, out io.Writer) error {
	if stopErr == nil {
		return runErr
	}
	var exitErr *host.ExitError
	if !errors.As(runErr, &exitErr) {
		if runErr != nil {
			_, _ = fmt.Fprintf(out, "afm: %s\n", singleLineRunError(runErr.Error()))
		}
		runErr = errors.Join(&host.ExitError{Code: 1, Silent: true}, runErr)
	}
	return errors.Join(runErr, stopErr)
}

func serverOf(srv *server.Server) stoppableServer {
	if srv == nil {
		return noServer{}
	}
	return srv
}

type noServer struct{}

func (noServer) Shutdown(context.Context) error { return nil }
func (noServer) Close() error                   { return nil }

func pendingWork(err error) string {
	var notDrained *engine.NotDrainedError
	if errors.As(err, &notDrained) && len(notDrained.Pending) > 0 {
		return strings.Join(notDrained.Pending, ", ")
	}
	return "the run"
}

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
