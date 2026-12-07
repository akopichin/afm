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
// and a turn takes minutes; once the owner pressed Ctrl+C, the process should be gone soon. After a drain the server
// gives its requests in flight serverStopPeriod: a client that stalls a request or stops reading must not keep the
// process alive.
const (
	drainPeriod          = 5 * time.Minute
	requestedDrainPeriod = 30 * time.Second
	serverStopPeriod     = 15 * time.Second
)

// stopPeriods are the periods of a stop.
type stopPeriods struct {
	unrequested time.Duration // no Ctrl+C yet
	requested   time.Duration // Ctrl+C came before or during the stop
	server      time.Duration // the server's requests in flight after a drain
}

// runStopPeriods are the periods of `afm run`; tests shorten them.
var runStopPeriods = stopPeriods{unrequested: drainPeriod, requested: requestedDrainPeriod, server: serverStopPeriod}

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
	late, drainErr := drainRun(signal, run, periods, out)
	if drainErr == nil {
		serverErr := stopServer(srv, periods.server)
		reportStopError(out, "server shutdown", serverErr)
		closeErr := run.Close()
		reportStopError(out, "close", closeErr)
		return errors.Join(serverErr, closeErr)
	}
	// The connections drop at once, when the retry ends, so no request reaches the run while Close releases it.
	_ = srv.Close()
	if late != nil {
		// Shutdown and Close never overlap. The engine bounds the call still waiting, and its answer is the latest
		// news of the work that did not finish.
		drainErr = afterRetry(drainErr, (<-late).err)
	}
	_, _ = fmt.Fprintf(out, "afm: shutdown: %s; stopping without a drain\n", notFinished(drainErr))
	closeErr := run.Close()
	reportStopError(out, "close", closeErr)
	return errors.Join(drainErr, closeErr)
}

// stopServer waits up to period for the server's requests in flight, then drops the connections still open.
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

// drainRun gives the run one drain period and, if work still runs then, exactly one more, with the server up: a worker
// may need it. A Ctrl+C ends the period it comes in at once, and the retry after it waits the short period; a Ctrl+C
// that came before the stop ends the first period before it begins. err names the work still running when the retry
// ended; late delivers a Shutdown call still waiting then (see drainUntil).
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

// shutdownAnswer is the answer of one Shutdown call of the retry.
type shutdownAnswer struct {
	err    error
	inTime bool // the call returned before the retry ended
}

// drainUntil calls Shutdown until the retry ends and ends with it, so the server stops on time; a call still waiting
// then (the engine waits for an interrupted Assistant turn past any context) is returned to deliver its answer. A drain
// counts only if answered in time; the error names the work the engine reported last, starting with pending.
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
			pending = answer.err // the next call waits for the work the engine names now
		default:
			return nil, answer.err // drained in time, or failed otherwise
		}
	}
}

// stillRuns reports whether the retry has not ended yet. The clock decides at the deadline: a context's timer cancels
// it a moment after its deadline, and until then Err is still nil. Err still decides a Ctrl+C.
func stillRuns(retry context.Context) bool {
	deadline, bounded := retry.Deadline()
	return retry.Err() == nil && (!bounded || time.Now().Before(deadline))
}

// afterRetry is the drain's error once a Shutdown call answered after the retry ended: work the answer names is the
// latest news, and a drain it reports came too late to count.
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

// drainWithin waits for the first period's drain until period ends. The engine reports an interrupted Assistant turn
// still running after a few seconds per call, so a new call waits again: the period bounds the wait, and the last call
// may outlast it by those seconds — a retry follows anyway.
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
