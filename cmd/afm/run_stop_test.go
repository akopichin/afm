package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/config"
	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/server"
	"github.com/gorilla/websocket"
)

// Остановка прохода: Shutdown, пока сервер жив; недренированный ран получает ровно один повтор — ещё один срок той же
// длины (5 минут без запроса остановки, 30 s после Ctrl+C), затем сервер закрывается без ожидания, Close, код не 0.
// Логику проверяет подставной ран с короткими сроками; дочерний `afm run --mode core` держит настоящий ход Assistant.

// stopCall — что увидел один вызов Shutdown.
type stopCall struct {
	doneAtStart bool          // контекст уже закончился, когда вызов начался
	left        time.Duration // сколько оставалось до срока контекста в начале вызова
	took        time.Duration
	err         error // ошибка контекста, когда вызов вернулся
}

// fakeStoppableRun — ран, который отвечает на Shutdown функцией теста и записывает порядок шагов остановки вместе с
// шагами сервера (fakeServer).
type fakeStoppableRun struct {
	mu       sync.Mutex
	steps    []string
	calls    []stopCall
	started  chan int // номер начатого вызова Shutdown
	shutdown func(ctx context.Context, n int) error
	close    func() error // nil — Close без ошибки
	// serverDropped закрывается, когда остановка закрыла сервер без ожидания.
	serverDropped chan struct{}
}

func newFakeStoppableRun(shutdown func(ctx context.Context, n int) error) *fakeStoppableRun {
	return &fakeStoppableRun{started: make(chan int, 16), shutdown: shutdown, serverDropped: make(chan struct{})}
}

func (f *fakeStoppableRun) step(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, name)
}

func (f *fakeStoppableRun) Shutdown(ctx context.Context) error {
	start := time.Now()
	deadline, _ := ctx.Deadline()
	f.step("shutdown")
	f.mu.Lock()
	n := len(f.calls) + 1
	f.calls = append(f.calls, stopCall{doneAtStart: ctx.Err() != nil, left: time.Until(deadline)})
	f.mu.Unlock()
	select {
	case f.started <- n:
	default:
	}
	err := f.shutdown(ctx, n)
	f.mu.Lock()
	f.calls[n-1].took, f.calls[n-1].err = time.Since(start), ctx.Err()
	f.mu.Unlock()
	return err
}

func (f *fakeStoppableRun) Close() error {
	f.step("close")
	if f.close == nil {
		return nil
	}
	return f.close()
}

func (f *fakeStoppableRun) recorded() ([]string, []stopCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steps), slices.Clone(f.calls)
}

// fakeServer записывает шаги сервера в журнал подставного рана.
type fakeServer struct{ run *fakeStoppableRun }

func (s fakeServer) Shutdown(context.Context) error {
	s.run.step("server shutdown")
	return nil
}

func (s fakeServer) Close() error {
	s.run.step("server closed")
	close(s.run.serverDropped)
	return nil
}

// stopFake — stopRun подставного рана с его сервером.
func stopFake(signal context.Context, run *fakeStoppableRun, periods stopPeriods, out io.Writer) error {
	return stopRun(signal, run, fakeServer{run}, periods, out)
}

// stageAgentsRunning — ответ движка о незавершённых агентах стадий на контексте вызова.
func stageAgentsRunning(ctx context.Context) error {
	return &engine.NotDrainedError{Pending: []string{"stage agents"}, Err: ctx.Err()}
}

// assistantRunning — ответ движка о ходе Assistant, который не кончился за собственное ограниченное ожидание движка.
func assistantRunning(ctx context.Context) error {
	return &engine.NotDrainedError{Pending: []string{"assistant"}, Err: ctx.Err()}
}

// untilPeriodEnds — вызов, который работник держит до конца срока.
func untilPeriodEnds(ctx context.Context, _ int) error {
	<-ctx.Done()
	return stageAgentsRunning(ctx)
}

// stopRunCutByCtrlC — stopRun со сроком в час, который может закончить только Ctrl+C: остановка, не вернувшаяся за
// десять секунд, означает, что Ctrl+C её не оборвал.
func stopRunCutByCtrlC(signal context.Context, t *testing.T, run *fakeStoppableRun, periods stopPeriods, out *bytes.Buffer) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- stopFake(signal, run, periods, out) }()
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("stopRun still waits after Ctrl+C")
		return nil
	}
}

// Ран, дренированный первым вызовом: сервер останавливается штатно (с ожиданием запросов), Close — последним.
func TestStopRun_DrainedRunStopsTheServerThenClosesTheRun(t *testing.T) {
	run := newFakeStoppableRun(func(context.Context, int) error { return nil })
	var out bytes.Buffer

	err := stopFake(context.Background(), run, stopPeriods{unrequested: time.Hour, requested: time.Minute}, &out)

	if err != nil {
		t.Fatalf("stopRun = %v, want nil", err)
	}
	steps, calls := run.recorded()
	if want := []string{"shutdown", "server shutdown", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if len(calls) != 1 || calls[0].left < 59*time.Minute {
		t.Errorf("calls = %+v, want one call with the unrequested period", calls)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q, want none", out.String())
	}
}

// Работник не освобождается: ровно один повтор с тем же сроком пути, сервер жив во время обоих сроков, затем его
// соединения рвутся, Close, вывод называет незавершённых, ошибка доходит до вызывающего.
func TestStopRun_UndrainedRunIsRetriedOnceThenStoppedWithoutADrain(t *testing.T) {
	const wantUnrequested, wantRequested = 80 * time.Millisecond, 40 * time.Millisecond
	closeErr := &engine.NotDrainedError{Pending: []string{"stage agents"}}
	cases := []struct {
		name       string
		ctrlC      bool // Ctrl+C пришёл до начала остановки
		wantPeriod time.Duration
		wantOut    string
	}{
		{
			name:       "no stop requested",
			wantPeriod: wantUnrequested,
			wantOut: "afm: shutdown: stage agents still running; waiting up to 80ms more (Ctrl+C stops waiting)\n" +
				"afm: shutdown: stage agents did not finish; stopping without a drain\n" +
				"afm: close: engine: run not drained, stores left open: stage agents still running\n",
		},
		{
			name:       "Ctrl+C before the stop",
			ctrlC:      true,
			wantPeriod: wantRequested,
			wantOut: "afm: shutdown: stage agents still running; waiting up to 40ms more\n" +
				"afm: shutdown: stage agents did not finish; stopping without a drain\n" +
				"afm: close: engine: run not drained, stores left open: stage agents still running\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			signal, interrupt := context.WithCancel(context.Background())
			defer interrupt()
			if c.ctrlC {
				interrupt()
			}
			run := newFakeStoppableRun(untilPeriodEnds)
			run.close = func() error { return closeErr }
			var out bytes.Buffer

			err := stopFake(signal, run, stopPeriods{unrequested: wantUnrequested, requested: wantRequested}, &out)

			var notDrained *engine.NotDrainedError
			if !errors.Is(err, engine.ErrNotDrained) || !errors.As(err, &notDrained) || !slices.Equal(notDrained.Pending, []string{"stage agents"}) {
				t.Fatalf("stopRun = %v, want the undrained stage agents", err)
			}
			steps, calls := run.recorded()
			if want := []string{"shutdown", "shutdown", "server closed", "close"}; !slices.Equal(steps, want) {
				t.Errorf("steps = %v, want %v", steps, want)
			}
			if len(calls) != 2 {
				t.Fatalf("calls = %+v, want the first period and exactly one retry", calls)
			}
			first, retry := calls[0], calls[1]
			if c.ctrlC {
				// The owner already asked to stop: the first attempt does not wait, the Assistant is cut at once.
				if !first.doneAtStart {
					t.Errorf("first attempt = %+v, want it ended before it began", first)
				}
			} else if first.doneAtStart || first.took < c.wantPeriod || !errors.Is(first.err, context.DeadlineExceeded) {
				t.Errorf("first attempt = %+v, want it to wait %s", first, c.wantPeriod)
			}
			if retry.doneAtStart || retry.left > c.wantPeriod || retry.took < c.wantPeriod || !errors.Is(retry.err, context.DeadlineExceeded) {
				t.Errorf("retry = %+v, want it to wait %s", retry, c.wantPeriod)
			}
			if out.String() != c.wantOut {
				t.Errorf("output:\n%s\nwant:\n%s", out.String(), c.wantOut)
			}
		})
	}
}

// Повтор, который дренировал ран, — штатная остановка: сервер ждёт свои запросы, ошибки нет.
func TestStopRun_RetryThatDrainsEndsTheStopNormally(t *testing.T) {
	run := newFakeStoppableRun(func(ctx context.Context, n int) error {
		if n == 1 {
			return untilPeriodEnds(ctx, n)
		}
		return nil
	})
	var out bytes.Buffer

	err := stopFake(context.Background(), run, stopPeriods{unrequested: 40 * time.Millisecond, requested: time.Minute}, &out)

	if err != nil {
		t.Fatalf("stopRun = %v, want nil", err)
	}
	steps, _ := run.recorded()
	if want := []string{"shutdown", "shutdown", "server shutdown", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if want := "afm: shutdown: stage agents still running; waiting up to 40ms more (Ctrl+C stops waiting)\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

// Конец повтора окончателен. Вызов Shutdown, начатый внутри срока, ещё ждёт прерванный ход, когда срок кончается:
// сервер закрывается сразу, а ход, кончившийся после срока, не делает остановку штатной. Close — после этого вызова.
func TestStopRun_RetryEndsOnTimeWhileAShutdownCallStillWaits(t *testing.T) {
	var run *fakeStoppableRun
	run = newFakeStoppableRun(func(ctx context.Context, n int) error {
		if n == 1 {
			return untilPeriodEnds(ctx, n)
		}
		<-ctx.Done()
		// The engine still waits for the turn; it ends only once the server is gone, or never.
		select {
		case <-run.serverDropped:
			run.step("turn ended")
			return nil
		case <-time.After(5 * time.Second):
			return stageAgentsRunning(ctx)
		}
	})
	var out bytes.Buffer

	err := stopFake(context.Background(), run, stopPeriods{unrequested: 40 * time.Millisecond, requested: time.Minute}, &out)

	if !errors.Is(err, engine.ErrNotDrained) {
		t.Fatalf("stopRun = %v, want ErrNotDrained: the work ran past the retry", err)
	}
	steps, _ := run.recorded()
	if want := []string{"shutdown", "shutdown", "server closed", "turn ended", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	want := "afm: shutdown: stage agents still running; waiting up to 40ms more (Ctrl+C stops waiting)\n" +
		"afm: shutdown: stage agents did not finish; stopping without a drain\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Работа, которую называет движок, меняется за повтор: агенты стадии кончились, а прерванный ход Assistant ещё идёт.
// Остановка без дренажа называет работу, о которой движок сообщил последней, — в ответе внутри срока или в ответе
// вызова, который ещё ждал в конце срока, — а не работу из первого срока.
func TestStopRun_ForcedStopNamesTheWorkTheEngineReportedLast(t *testing.T) {
	cases := []struct {
		name  string
		retry func(run *fakeStoppableRun, ctx context.Context, n int) error // вызовы повтора, n ≥ 2
	}{
		{
			// The engine named the Assistant within the retry; the next call waited for the turn past the retry.
			name: "answer within the retry",
			retry: func(run *fakeStoppableRun, ctx context.Context, n int) error {
				if n == 2 {
					return assistantRunning(ctx)
				}
				return untilServerDropped(run, nil)
			},
		},
		{
			// The stage agents ended near the end of the retry, and the same call still waited for the turn then.
			name: "answer of the call still waiting",
			retry: func(run *fakeStoppableRun, ctx context.Context, _ int) error {
				<-ctx.Done()
				return untilServerDropped(run, assistantRunning(ctx))
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var run *fakeStoppableRun
			run = newFakeStoppableRun(func(ctx context.Context, n int) error {
				if n == 1 {
					return untilPeriodEnds(ctx, n)
				}
				return c.retry(run, ctx, n)
			})
			var out bytes.Buffer

			err := stopFake(context.Background(), run, stopPeriods{unrequested: 40 * time.Millisecond, requested: time.Minute}, &out)

			var notDrained *engine.NotDrainedError
			if !errors.As(err, &notDrained) || !slices.Equal(notDrained.Pending, []string{"assistant"}) {
				t.Fatalf("stopRun = %v, want the undrained assistant", err)
			}
			want := "afm: shutdown: stage agents still running; waiting up to 40ms more (Ctrl+C stops waiting)\n" +
				"afm: shutdown: assistant did not finish; stopping without a drain\n"
			if out.String() != want {
				t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
			}
		})
	}
}

// expiringRetry — повтор, срок которого кончает сам тест: Err сообщает конец срока, как только тест его объявил, а Done
// не закрывается никогда. Так ответ вызова оказывается у drainUntil раньше, чем тот увидит конец срока.
type expiringRetry struct {
	context.Context
	expired atomic.Bool
}

func (r *expiringRetry) Done() <-chan struct{} { return nil }

func (r *expiringRetry) Err() error {
	if r.expired.Load() {
		return context.DeadlineExceeded
	}
	return nil
}

// Ход кончился уже после конца повтора, и ответ «дренирован» готов раньше, чем drainUntil обработал конец срока: такой
// дренаж запоздал и не засчитывается, остановка называет работу, о которой движок сообщил последней.
func TestDrainUntil_DrainAnsweredAfterTheRetryEndedDoesNotCount(t *testing.T) {
	retry := &expiringRetry{Context: context.Background()}
	run := newFakeStoppableRun(func(context.Context, int) error {
		retry.expired.Store(true) // the retry ends while the engine still waits for the turn
		return nil                // and the turn ends right after it
	})
	pending := &engine.NotDrainedError{Pending: []string{"assistant"}}

	late, err := drainUntil(retry, run, pending)

	if late != nil {
		t.Fatal("drainUntil handed over a call that has already answered")
	}
	if err != error(pending) {
		t.Fatalf("drainUntil = %v, want the assistant still running: the drain came after the retry", err)
	}
}

// unnoticedDeadline — повтор, срок которого прошёл, а горутина таймера контекста ещё не отменила его: Deadline уже в
// прошлом, Err даёт nil, Done не закрывается.
type unnoticedDeadline struct {
	context.Context
	deadline time.Time
}

func (r unnoticedDeadline) Deadline() (time.Time, bool) { return r.deadline, true }
func (unnoticedDeadline) Done() <-chan struct{}         { return nil }
func (unnoticedDeadline) Err() error                    { return nil }

// Ход кончился сразу после срока повтора, когда контекст ещё не сообщил о его конце: срок решают часы, такой дренаж
// запоздал и не засчитывается.
func TestDrainUntil_DrainAnsweredPastTheDeadlineBeforeTheContextNoticedDoesNotCount(t *testing.T) {
	retry := unnoticedDeadline{Context: context.Background(), deadline: time.Now().Add(20 * time.Millisecond)}
	run := newFakeStoppableRun(func(context.Context, int) error {
		time.Sleep(time.Until(retry.deadline) + 10*time.Millisecond) // the turn ends just past the deadline
		return nil
	})
	pending := &engine.NotDrainedError{Pending: []string{"assistant"}}

	late, err := drainUntil(retry, run, pending)

	if late != nil {
		t.Fatal("drainUntil handed over a call that has already answered")
	}
	if err != error(pending) {
		t.Fatalf("drainUntil = %v, want the assistant still running: the drain came after the deadline", err)
	}
}

// untilServerDropped — вызов, который движок держит, пока остановка не закрыла сервер, и затем отвечает answer.
func untilServerDropped(run *fakeStoppableRun, answer error) error {
	select {
	case <-run.serverDropped:
	case <-time.After(5 * time.Second):
	}
	return answer
}

// Движок ждёт прерванный ход Assistant лишь несколько секунд на вызов и отвечает «ещё идёт» раньше конца срока. Срок
// ждёт сам: afm вызывает Shutdown снова, сервер жив, а ход, кончившийся до конца срока, даёт штатную остановку —
// без второго объявления и без закрытия без дренажа.
func TestStopRun_PeriodOutlastsTheEnginesBoundedWait(t *testing.T) {
	// boundedWait — ответ движка о ходе, который не кончился за его собственное ожидание, пока срок ещё идёт.
	boundedWait := func(ctx context.Context) error {
		time.Sleep(10 * time.Millisecond)
		return assistantRunning(ctx)
	}
	cases := []struct {
		name      string
		ctrlC     bool
		drainedAt int // номер вызова Shutdown, на котором ход кончился
		wantOut   string
	}{
		{name: "first period", drainedAt: 2},
		{name: "retry after Ctrl+C", ctrlC: true, drainedAt: 4, wantOut: "afm: shutdown: assistant still running; waiting up to 1m0s more\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			signal, interrupt := context.WithCancel(context.Background())
			defer interrupt()
			if c.ctrlC {
				interrupt()
			}
			run := newFakeStoppableRun(func(ctx context.Context, n int) error {
				switch {
				case n == c.drainedAt:
					return nil
				case ctx.Err() != nil:
					return assistantRunning(ctx)
				default:
					return boundedWait(ctx)
				}
			})
			var out bytes.Buffer

			err := stopFake(signal, run, stopPeriods{unrequested: time.Minute, requested: time.Minute}, &out)

			if err != nil {
				t.Fatalf("stopRun = %v, want nil: the turn ended within the period", err)
			}
			steps, _ := run.recorded()
			want := append(slices.Repeat([]string{"shutdown"}, c.drainedAt), "server shutdown", "close")
			if !slices.Equal(steps, want) {
				t.Errorf("steps = %v, want %v", steps, want)
			}
			if out.String() != c.wantOut {
				t.Errorf("output = %q, want %q", out.String(), c.wantOut)
			}
		})
	}
}

// Ctrl+C во время длинного первого срока обрывает его сразу, а повтор ждёт короткий срок.
func TestStopRun_CtrlCCutsTheLongAttemptAndTheRetryWaitsTheShortPeriod(t *testing.T) {
	const wantRequested = 40 * time.Millisecond
	signal, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	run := newFakeStoppableRun(untilPeriodEnds)
	go func() {
		<-run.started
		interrupt()
	}()
	var out bytes.Buffer

	err := stopRunCutByCtrlC(signal, t, run, stopPeriods{unrequested: time.Hour, requested: wantRequested}, &out)

	if !errors.Is(err, engine.ErrNotDrained) {
		t.Fatalf("stopRun = %v, want ErrNotDrained", err)
	}
	_, calls := run.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want two", calls)
	}
	if first := calls[0]; !errors.Is(first.err, context.Canceled) {
		t.Errorf("first attempt = %+v, want it cut by Ctrl+C", first)
	}
	if retry := calls[1]; retry.doneAtStart || retry.left > wantRequested || !errors.Is(retry.err, context.DeadlineExceeded) {
		t.Errorf("retry = %+v, want the short period %s", retry, wantRequested)
	}
	if !strings.Contains(out.String(), "waiting up to 40ms more\n") {
		t.Errorf("output = %q, want the retry announced with the short period", out.String())
	}
}

// Ctrl+C во время длинного повтора тоже обрывает его сразу: третьего срока нет, остановка идёт без дренажа.
func TestStopRun_CtrlCDuringTheLongRetryStopsWithoutWaiting(t *testing.T) {
	signal, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	run := newFakeStoppableRun(untilPeriodEnds)
	go func() {
		<-run.started
		<-run.started
		interrupt()
	}()
	var out bytes.Buffer

	err := stopRunCutByCtrlC(signal, t, run, stopPeriods{unrequested: 200 * time.Millisecond, requested: time.Hour}, &out)

	if !errors.Is(err, engine.ErrNotDrained) {
		t.Fatalf("stopRun = %v, want ErrNotDrained", err)
	}
	steps, calls := run.recorded()
	if len(calls) != 2 || !errors.Is(calls[1].err, context.Canceled) {
		t.Fatalf("calls = %+v, want the retry cut by Ctrl+C", calls)
	}
	if want := []string{"shutdown", "shutdown", "server closed", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
}

// Повтор — только для незавершённого дренажа: другая ошибка Shutdown сразу ведёт к остановке без дренажа.
func TestStopRun_OtherShutdownErrorIsNotRetried(t *testing.T) {
	run := newFakeStoppableRun(func(context.Context, int) error { return engine.ErrClosed })
	var out bytes.Buffer

	err := stopFake(context.Background(), run, stopPeriods{unrequested: time.Hour, requested: time.Minute}, &out)

	if !errors.Is(err, engine.ErrClosed) {
		t.Fatalf("stopRun = %v, want ErrClosed", err)
	}
	steps, _ := run.recorded()
	if want := []string{"shutdown", "server closed", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if want := "afm: shutdown: engine: run closed; stopping without a drain\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

// Остановка без дренажа рвёт соединения настоящего сервера раньше, чем Close рана: обработчик, который ещё читает тело
// запроса, получает ошибку, а WebSocket, чья запись застряла на клиенте, который не читает, закрыт вместе с его
// обработчиком, — пока Close задержан и ни один запрос до рана не доходит.
func TestStopRun_ForcedStopDropsEveryConnectionBeforeTheRunCloses(t *testing.T) {
	events := newPushedEvents()
	srv, addr, readErr := serveStalledRequest(t, server.Config{
		UIBus:       events,
		WSWriteWait: time.Minute, // the blocked write does not end by itself during the test
	})
	ws := blockWebSocketWrite(t, addr, events)
	defer func() { _ = ws.Close() }()

	run := newFakeStoppableRun(untilPeriodEnds)
	var requestEnded, webSocketEnded bool
	run.close = func() error {
		select {
		case err := <-readErr:
			requestEnded = err != nil
		case <-time.After(5 * time.Second):
		}
		select {
		case <-events.unsubscribed:
			webSocketEnded = srv.ConnectedClients() == 0
		case <-time.After(5 * time.Second):
		}
		return nil
	}
	var out bytes.Buffer

	err := stopRun(context.Background(), run, srv, stopPeriods{unrequested: 10 * time.Millisecond, requested: 10 * time.Millisecond}, &out)

	if !errors.Is(err, engine.ErrNotDrained) {
		t.Fatalf("stopRun = %v, want ErrNotDrained", err)
	}
	if !requestEnded {
		t.Error("the request was still being read while the run closed: the forced stop kept its connection")
	}
	if !webSocketEnded {
		t.Error("the WebSocket was still served while the run closed: the forced stop kept its connection")
	}
}

// serveStalledRequest starts a real server from sc on a loopback port with a client whose request body never
// arrives in full; readErr receives the handler's read error once its connection drops.
func serveStalledRequest(t *testing.T, sc server.Config) (srv *server.Server, addr string, readErr <-chan error) {
	t.Helper()
	reading := make(chan struct{})
	readErrs := make(chan error, 1)
	sc.UI = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(reading)
		_, err := io.ReadAll(r.Body)
		readErrs <- err
	})
	if sc.RedactSecrets == nil {
		sc.RedactSecrets = testenv.RedactSecrets
	}
	srv = server.New(sc)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if addr, err = srv.StartOn(ln); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// The body is announced longer than sent, so the handler keeps reading it.
	if _, err := fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: 100\r\n\r\npartial", addr); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reading:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not start")
	}
	return srv, addr, readErrs
}

// После дренажа клиент, застрявший в теле запроса, не держит процесс: сервер ждёт запросы ограниченный срок, затем
// рвёт соединения, ран всё равно закрывается, а остановка сообщает ошибку сервера.
func TestStopRun_StalledClientCannotHoldTheServerStopAfterADrain(t *testing.T) {
	srv, _, readErr := serveStalledRequest(t, server.Config{})
	run := newFakeStoppableRun(func(context.Context, int) error { return nil })
	var out bytes.Buffer
	result := make(chan error, 1)

	go func() {
		result <- stopRun(context.Background(), run, srv, stopPeriods{unrequested: time.Hour, requested: time.Minute, server: 50 * time.Millisecond}, &out)
	}()

	var err error
	select {
	case err = <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("stopRun still waits for a client that stalls its request")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stopRun = %v, want the server's deadline error", err)
	}
	if steps, _ := run.recorded(); !slices.Equal(steps, []string{"shutdown", "close"}) {
		t.Errorf("run steps = %v, want the run closed after the server", steps)
	}
	select {
	case err := <-readErr:
		if err == nil {
			t.Error("the stalled request read a whole body")
		}
	case <-time.After(5 * time.Second):
		t.Error("the stalled request was still being read after the stop: its connection was not dropped")
	}
	if !strings.Contains(out.String(), "afm: server shutdown: ") {
		t.Errorf("output = %q, want the server error reported", out.String())
	}
}

// pushedEvents — поток событий UI, который наполняет сам тест. Канал без буфера: отправка проходит, только когда
// писатель WebSocket свободен.
type pushedEvents struct {
	events       chan bus.Event
	unsubscribed chan struct{}
}

func newPushedEvents() *pushedEvents {
	return &pushedEvents{events: make(chan bus.Event), unsubscribed: make(chan struct{})}
}

func (p *pushedEvents) Subscribe(int) (uint64, <-chan bus.Event) { return 1, p.events }
func (p *pushedEvents) Unsubscribe(uint64)                       { close(p.unsubscribed) }
func (p *pushedEvents) SubscriberDroppedCount(uint64) uint64     { return 0 }

// blockWebSocketWrite подключает к /ws клиента, который не читает, и шлёт большие события, пока писатель сервера не
// застрянет в записи ему: следующее событие он уже не берёт.
func blockWebSocketWrite(t *testing.T, addr string, events *pushedEvents) *websocket.Conn {
	t.Helper()
	ws, resp, err := websocket.DefaultDialer.Dial("ws://"+addr+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	big := bus.Event{Type: "test", Data: strings.Repeat("x", 1<<20)}
	select {
	case events.events <- big:
	case <-time.After(5 * time.Second):
		t.Fatal("the WebSocket writer did not start")
	}
	for range 256 {
		select {
		case events.events <- big:
		case <-time.After(500 * time.Millisecond):
			return ws
		}
	}
	t.Fatal("the server wrote 256 MiB to a client that does not read")
	return nil
}

// lateSignal — Ctrl+C, пришедший, пока выбирается повтор: первое чтение Err ещё видит nil, следующие — Canceled, а
// Done уже закрыт.
type lateSignal struct {
	context.Context
	reads atomic.Int32
	done  chan struct{}
}

func newLateSignal() *lateSignal {
	s := &lateSignal{Context: context.Background(), done: make(chan struct{})}
	close(s.done)
	return s
}

func (s *lateSignal) Done() <-chan struct{} { return s.done }

func (s *lateSignal) Err() error {
	if s.reads.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

// Ctrl+C посреди выбора повтора не оставляет длинный повтор, который он уже не может оборвать: срок, родитель и
// объявление берутся из одного взгляда на сигнал.
func TestRetryPeriod_CtrlCDuringTheChoiceNeverLeavesALongRetryItCannotEnd(t *testing.T) {
	retry, cancel, waiting := retryPeriod(newLateSignal(), stopPeriods{unrequested: time.Hour, requested: time.Minute})
	defer cancel()

	deadline, _ := retry.Deadline()
	if left := time.Until(deadline); left > time.Minute && retry.Err() == nil {
		t.Fatalf("retry %q waits %s and the Ctrl+C does not end it", waiting, left.Round(time.Minute))
	}
}

// Ошибка остановки не даёт процессу выйти с 0 и не печатает справку, но не перебивает код, который ран уже выбрал;
// обычная ошибка рана печатается сама.
func TestWithStopError_KeepsTheRunsExitCode(t *testing.T) {
	stopErr := &engine.NotDrainedError{Pending: []string{"assistant"}}
	interrupted := &host.ExitError{Code: interruptedExitCode, Silent: true}
	held := &host.ExitError{Code: budgetHeldExitCode, Silent: true}
	plain := errors.New("persist run completion: disk full")
	cases := []struct {
		name     string
		runErr   error
		stopErr  error
		wantCode int // 0 — ошибки нет
		wantOut  string
	}{
		{name: "clean run, clean stop"},
		{name: "clean run, undrained stop", stopErr: stopErr, wantCode: 1},
		{name: "interrupted run, clean stop", runErr: interrupted, wantCode: interruptedExitCode},
		{name: "interrupted run, undrained stop", runErr: interrupted, stopErr: stopErr, wantCode: interruptedExitCode},
		{name: "budget hold, undrained stop", runErr: held, stopErr: stopErr, wantCode: budgetHeldExitCode},
		{name: "run error, undrained stop", runErr: plain, stopErr: stopErr, wantCode: 1, wantOut: "afm: persist run completion: disk full\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			err := withStopError(c.runErr, c.stopErr, &out)
			if out.String() != c.wantOut {
				t.Errorf("output = %q, want %q", out.String(), c.wantOut)
			}
			if c.wantCode == 0 {
				if err != nil {
					t.Fatalf("withStopError = %v, want nil", err)
				}
				return
			}
			var exitErr *host.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != c.wantCode || !exitErr.Silent {
				t.Fatalf("withStopError = %v, want a silent exit %d", err, c.wantCode)
			}
			if c.stopErr != nil && !errors.Is(err, engine.ErrNotDrained) {
				t.Errorf("withStopError = %v, want the stop's error kept for the caller", err)
			}
			if c.runErr != nil && !errors.Is(err, c.runErr) {
				t.Errorf("withStopError = %v, want the run's error kept for the caller", err)
			}
		})
	}
}

// Цикл, чья остановка не дренировала ран, — последний: следующий цикл не начинается, код выхода — исход цикла
// (прерывание между циклами остаётся 130), но не 0.
func TestRepeatLoop_StopThatDidNotDrainStartsNoNextCycle(t *testing.T) {
	cases := []struct {
		name     string
		ctrlC    bool // Ctrl+C между циклами
		wantCode int
	}{
		{name: "no interrupt", wantCode: 1},
		{name: "interrupt between cycles", ctrlC: true, wantCode: interruptedExitCode},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newCycleFixture(t)
			fx.write("flow.yaml", fx.flowYAML(flowSpec{repeat: "{max_cycles: 3}"}))
			ctx, cancel := context.WithTimeout(context.Background(), loopTestTimeout)
			defer cancel()
			prev := executeCycle
			executeCycle = func(ctx context.Context, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
				res, err := prev(ctx, f, cfg, hooks, opts)
				if c.ctrlC {
					cancel()
				}
				res.StopErr = &engine.NotDrainedError{Pending: []string{"assistant"}}
				return res, err
			}
			t.Cleanup(func() { executeCycle = prev })

			err := fx.run(ctx, testCycleConfig())

			var exitErr *host.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != c.wantCode || !errors.Is(err, engine.ErrNotDrained) {
				t.Fatalf("error = %v, want exit code %d with the stop's error", err, c.wantCode)
			}
			if got := fx.ticks(); got != 1 {
				t.Fatalf("cycles run = %d, want 1", got)
			}
			if got := len(fx.runDirs()); got != 1 {
				t.Fatalf("run dirs = %d, want 1", got)
			}
		})
	}
}

// --- настоящий ран: ход Assistant держит остановку ---

// Последний цикл, чья остановка не дренировала ран, не запускает финальную очистку keep_runs: как при любой ошибке, все
// раны остаются — и когда повторение кончилось по max_cycles, и когда его остановил бюджет.
func TestRepeatLoop_StopThatDidNotDrainKeepsEveryRun(t *testing.T) {
	cases := []struct {
		name   string
		budget bool // бюджет остановил повторение после второго цикла
	}{
		{name: "max_cycles reached"},
		{name: "budget limit reached", budget: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newCycleFixture(t)
			fx.write("flow.yaml", fx.flowYAML(flowSpec{repeat: "{max_cycles: 2, keep_runs: 1}"}))
			prev := executeCycle
			executeCycle = func(ctx context.Context, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
				res, err := prev(ctx, f, cfg, hooks, opts)
				if opts.cycle == 2 {
					res.StopErr = &engine.NotDrainedError{Pending: []string{"assistant"}}
					if c.budget {
						res.Budget = &engine.BudgetOutcome{Held: true}
					}
				}
				return res, err
			}
			t.Cleanup(func() { executeCycle = prev })

			err := fx.runWithTimeout(testCycleConfig())

			var exitErr *host.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != 1 || !errors.Is(err, engine.ErrNotDrained) {
				t.Fatalf("error = %v, want exit code 1 with the stop's error", err)
			}
			if got := fx.ticks(); got != 2 {
				t.Fatalf("cycles run = %d, want 2", got)
			}
			if got := len(fx.runDirs()); got != 2 {
				t.Fatalf("run dirs = %d, want both runs kept", got)
			}
		})
	}
}

// heldAssistant — подставной Assistant, чей ход переживает SIGINT (записывает его) и кончается, только когда тест
// его отпустит: пока ход идёт, движок не может дренировать ран.
type heldAssistant struct {
	pidFile, interrupted, released string
}

func newHeldAssistant(t *testing.T, fx *coreFixture) *heldAssistant {
	t.Helper()
	dir := t.TempDir()
	a := &heldAssistant{
		pidFile:     filepath.Join(dir, "assistant.pid"),
		interrupted: filepath.Join(dir, "interrupted"),
		released:    filepath.Join(dir, "released"),
	}
	script := fx.write("assistant.sh", fmt.Sprintf("#!/bin/sh\ntrap 'echo int >> %s' INT\necho $$ > %s\nwhile [ ! -f %s ]; do sleep 0.1; done\n",
		a.interrupted, a.pidFile, a.released))
	if err := os.Chmod(script, 0o755); err != nil { //nolint:gosec // test fixture: an executable fake agent
		t.Fatal(err)
	}
	fx.writeProjectConfig(t, "client:\n  command: "+script+"\n")
	return a
}

// startTurn отправляет Assistant сообщение и ждёт, пока его ход запустит подставной процесс; группа процесса
// убивается в cleanup, если afm её оставил.
func (a *heldAssistant) startTurn(t *testing.T, base string) {
	t.Helper()
	sendAssistantMessage(t, base, "r4-held-turn")
	var pid int
	waitFor(t, "the Assistant turn to start its process", func() bool {
		raw, err := os.ReadFile(a.pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
}

func (a *heldAssistant) release(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(a.released, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (a *heldAssistant) wasInterrupted() bool {
	_, err := os.Stat(a.interrupted)
	return err == nil
}

// sendAssistantMessage отправляет сообщение в чат Assistant так же, как модальное окно dashboard.
func sendAssistantMessage(t *testing.T, base, clientMessageID string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/api/side-agent/messages",
		strings.NewReader(`{"client_message_id":"`+clientMessageID+`","text":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/side-agent/messages = %d, want 202", resp.StatusCode)
	}
}

// runtimeState читает /api/runtime без требования готовности: во время остановки ран уже не готов.
// apiAnswers сообщает, принимает ли ещё HTTP-сервер дочернего afm запросы.
func apiAnswers(base string) bool {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/api/runtime")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

func runtimeState(t *testing.T, base string) (runID string, ready bool) {
	t.Helper()
	var rt struct {
		RunID string `json:"run_id"`
		Ready bool   `json:"ready"`
	}
	decodeDashboardJSON(t, base+"/api/runtime", &rt)
	return rt.RunID, rt.Ready
}

const retryAfterCtrlC = "afm: shutdown: assistant still running; waiting up to 30s more\n"

// afmRunTestRequestedDrainEnv задаёт дочернему afm срок после Ctrl+C (см. TestMain): ход Assistant после SIGINT движок
// добивает SIGKILL через 15 s, и «не кончается» он только при сроке короче этого.
const afmRunTestRequestedDrainEnv = "AFM_RUN_TEST_REQUESTED_DRAIN_PERIOD"

// childRequestedDrain — короткий срок после Ctrl+C у дочернего afm: короче 5 s, которые движок ждёт прерванный ход
// Assistant за один вызов Shutdown, поэтому повтор кончается, пока этот вызов ещё ждёт.
const childRequestedDrain = time.Second

// shortRetryAfterCtrlC — объявление повтора со сроком childRequestedDrain.
const shortRetryAfterCtrlC = "afm: shutdown: assistant still running; waiting up to 1s more\n"

// engineAssistantWait — дольше, чем движок ждёт прерванный ход Assistant за один вызов Shutdown (5 s).
const engineAssistantWait = 6 * time.Second

// Между циклами остановку никто не просил: Shutdown ждёт ход Assistant, не прерывая его, API первого рана отвечает
// всё это время, а после конца хода сервер закрывается и следующий цикл поднимает свой на том же порту.
func TestCoreChild_StopBetweenCyclesWaitsForTheAssistantTurnWithTheAPIUp(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{repeat: "{max_cycles: 2}"}))
	assistant := newHeldAssistant(t, fx)

	child := fx.startCore(t, []string{"AFM_SIDEAGENT=1"})
	child.waitOutput(t, interCycleHold)
	first := fx.runtimeRunID(t)
	assistant.startTurn(t, fx.base())

	waitFor(t, "the first cycle to begin its stop", func() bool {
		runID, ready := runtimeState(t, fx.base())
		return runID == first && !ready
	})
	time.Sleep(300 * time.Millisecond)
	if runID, _ := runtimeState(t, fx.base()); runID != first {
		t.Fatalf("/api/runtime serves run %q during the stop, want the first run %s", runID, first)
	}
	if assistant.wasInterrupted() {
		t.Fatal("the stop interrupted the Assistant turn, want it to wait for the turn")
	}

	assistant.release(t)
	child.waitOutput(t, holdingFinalState)
	if second := fx.runtimeRunID(t); second == first {
		t.Fatalf("the second cycle serves run %s again, want a new run on the same port", second)
	}
	if code := child.interrupt(t); code != 0 {
		t.Fatalf("exit code = %d, want 0; output:\n%s", code, child.out.String())
	}
	if strings.Contains(child.out.String(), "afm: shutdown:") {
		t.Errorf("a drained stop reported a problem:\n%s", child.out.String())
	}
	requirePortFree(t, fx.port)
}

// После Ctrl+C ход Assistant, переживший прерывание, даёт один повтор со сроком 30 s. Ход кончается позже, чем движок
// ждёт его за один вызов Shutdown, но в пределах срока: API отвечает всё это время, процесс выходит с 0, порт и
// журнал рана освобождены.
func TestCoreChild_InterruptedStopRetriesWithTheAPIUpUntilTheTurnEnds(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	assistant := newHeldAssistant(t, fx)

	child := fx.startCore(t, []string{"AFM_SIDEAGENT=1"})
	child.waitOutput(t, holdingFinalState)
	runID := fx.runtimeRunID(t)
	assistant.startTurn(t, fx.base())
	if err := child.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}

	child.waitOutput(t, retryAfterCtrlC)
	time.Sleep(engineAssistantWait)
	if got, _ := runtimeState(t, fx.base()); got != runID {
		t.Fatalf("/api/runtime %s into the retry serves %q, want run %s", engineAssistantWait, got, runID)
	}
	assistant.release(t)

	if code := child.exitCode(t); code != 0 {
		t.Fatalf("exit code = %d, want 0; output:\n%s", code, child.out.String())
	}
	if n := strings.Count(child.out.String(), "still running"); n != 1 {
		t.Errorf("the stop announced %d retries, want 1:\n%s", n, child.out.String())
	}
	if strings.Contains(child.out.String(), "did not finish") {
		t.Errorf("a stop that drained on the retry reported a forced stop:\n%s", child.out.String())
	}
	requirePortFree(t, fx.port)
	lock, err := implstate.TryLockRun(fx.runDir(runID))
	if err != nil {
		t.Fatalf("run lock still held after exit: Close did not close the Store: %v", err)
	}
	_ = lock.Close()
}

// Ход, который переживает повтор: срок кончается, пока движок ещё ждёт ход в начатом вызове Shutdown. Сервер
// закрывается в конце срока, а ход, кончившийся после него, не делает остановку штатной: ровно один повтор, afm
// называет Assistant и выходит с 1 вместо 0 обычного конца core.
func TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	assistant := newHeldAssistant(t, fx)

	child := fx.startCore(t, []string{"AFM_SIDEAGENT=1", afmRunTestRequestedDrainEnv + "=" + childRequestedDrain.String()})
	child.waitOutput(t, holdingFinalState)
	assistant.startTurn(t, fx.base())
	if err := child.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}

	child.waitOutput(t, shortRetryAfterCtrlC)
	// Past the retry, while the engine still waits up to 5 s for the turn in the call the retry began.
	time.Sleep(2 * childRequestedDrain)
	if apiAnswers(fx.base()) {
		t.Fatal("/api/runtime still answers after the retry ended")
	}
	assistant.release(t)

	if code := child.exitCode(t); code != 1 {
		t.Fatalf("exit code = %d, want 1; output:\n%s", code, child.out.String())
	}
	out := child.out.String()
	if n := strings.Count(out, shortRetryAfterCtrlC); n != 1 {
		t.Errorf("the stop announced %d retries, want exactly 1:\n%s", n, out)
	}
	if !strings.Contains(out, "afm: shutdown: assistant did not finish; stopping without a drain\n") {
		t.Errorf("output does not name the Assistant as not finished:\n%s", out)
	}
	requirePortFree(t, fx.port)
}

// Ctrl+C в паузе между циклами, а ход Assistant не кончается за срок: остановка идёт без дренажа и называет Assistant,
// следующий цикл не начинается, а код выхода остаётся кодом прерывания 130.
func TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{repeat: "{max_cycles: 2}"}))
	assistant := newHeldAssistant(t, fx)

	child := fx.startCore(t, []string{"AFM_SIDEAGENT=1", afmRunTestRequestedDrainEnv + "=" + childRequestedDrain.String()})
	child.waitOutput(t, interCycleHold)
	assistant.startTurn(t, fx.base())

	if code := child.interrupt(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	out := child.out.String()
	for _, want := range []string{
		"afm: shutdown: assistant did not finish; stopping without a drain\n",
		"afm: interrupted — run `afm run` again to resume\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "afm: starting cycle 2") {
		t.Errorf("the next cycle started after a stop without a drain:\n%s", out)
	}
	requirePortFree(t, fx.port)
}
