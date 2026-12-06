package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/testkit/state"
)

// Остановка прохода: Shutdown, пока сервер жив; недренированный ран получает ровно один повтор с тем же сроком (5 минут
// без запроса остановки, 30 s после Ctrl+C), затем сервер закрывается без ожидания, Close, код не 0. Логику проверяет
// подставной ран с короткими сроками; дочерний `afm run --mode core` держит настоящий ход Assistant.

// stopAttempt — что увидел один вызов Shutdown.
type stopAttempt struct {
	doneAtStart bool          // контекст уже закончился, когда попытка началась
	left        time.Duration // сколько оставалось до срока контекста в начале попытки
	took        time.Duration
	err         error // ошибка контекста, когда попытка вернулась
}

// fakeStoppableRun — ран, который отвечает на Shutdown функцией теста и записывает порядок шагов остановки.
type fakeStoppableRun struct {
	mu       sync.Mutex
	steps    []string
	attempts []stopAttempt
	started  chan int // номер начатой попытки
	shutdown func(ctx context.Context, n int) error
	closeErr error
}

func newFakeStoppableRun(shutdown func(ctx context.Context, n int) error) *fakeStoppableRun {
	return &fakeStoppableRun{started: make(chan int, 2), shutdown: shutdown}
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
	n := len(f.attempts) + 1
	f.attempts = append(f.attempts, stopAttempt{doneAtStart: ctx.Err() != nil, left: time.Until(deadline)})
	f.mu.Unlock()
	f.started <- n
	err := f.shutdown(ctx, n)
	f.mu.Lock()
	f.attempts[n-1].took, f.attempts[n-1].err = time.Since(start), ctx.Err()
	f.mu.Unlock()
	return err
}

func (f *fakeStoppableRun) Close() error {
	f.step("close")
	return f.closeErr
}

// stopServer записывает, ждала ли остановка сервера его запросы (живой контекст) или нет.
func (f *fakeStoppableRun) stopServer(ctx context.Context) error {
	if ctx.Err() != nil {
		f.step("server without waiting")
	} else {
		f.step("server")
	}
	return nil
}

func (f *fakeStoppableRun) recorded() ([]string, []stopAttempt) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steps), slices.Clone(f.attempts)
}

// stageAgentsRunning — ответ движка о незавершённых агентах стадий на контексте попытки.
func stageAgentsRunning(ctx context.Context) error {
	return &engine.NotDrainedError{Pending: []string{"stage agents"}, Err: ctx.Err()}
}

// untilPeriodEnds — попытка, которую работник держит до конца её срока.
func untilPeriodEnds(ctx context.Context, _ int) error {
	<-ctx.Done()
	return stageAgentsRunning(ctx)
}

// stopRunCutByCtrlC — stopRun со сроком в час, который может закончить только Ctrl+C: остановка, не вернувшаяся за
// десять секунд, означает, что Ctrl+C её не оборвал.
func stopRunCutByCtrlC(signal context.Context, t *testing.T, run *fakeStoppableRun, periods stopPeriods, out *bytes.Buffer) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- stopRun(signal, run, run.stopServer, periods, out) }()
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("stopRun still waits after Ctrl+C")
		return nil
	}
}

// Ран, дренированный первой попыткой: сервер останавливается штатно (с ожиданием запросов), Close — последним.
func TestStopRun_DrainedRunStopsTheServerThenClosesTheRun(t *testing.T) {
	run := newFakeStoppableRun(func(context.Context, int) error { return nil })
	var out bytes.Buffer

	err := stopRun(context.Background(), run, run.stopServer, stopPeriods{unrequested: time.Hour, requested: time.Minute}, &out)

	if err != nil {
		t.Fatalf("stopRun = %v, want nil", err)
	}
	steps, attempts := run.recorded()
	if want := []string{"shutdown", "server", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if len(attempts) != 1 || attempts[0].left < 59*time.Minute {
		t.Errorf("attempts = %+v, want one attempt with the unrequested period", attempts)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q, want none", out.String())
	}
}

// Работник не освобождается: ровно один повтор с тем же сроком пути, сервер жив во время обеих попыток, затем он
// закрывается без ожидания, Close, вывод называет незавершённых, ошибка доходит до вызывающего.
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
			run.closeErr = closeErr
			var out bytes.Buffer

			err := stopRun(signal, run, run.stopServer, stopPeriods{unrequested: wantUnrequested, requested: wantRequested}, &out)

			var notDrained *engine.NotDrainedError
			if !errors.Is(err, engine.ErrNotDrained) || !errors.As(err, &notDrained) || !slices.Equal(notDrained.Pending, []string{"stage agents"}) {
				t.Fatalf("stopRun = %v, want the undrained stage agents", err)
			}
			steps, attempts := run.recorded()
			if want := []string{"shutdown", "shutdown", "server without waiting", "close"}; !slices.Equal(steps, want) {
				t.Errorf("steps = %v, want %v", steps, want)
			}
			if len(attempts) != 2 {
				t.Fatalf("attempts = %+v, want the first and exactly one retry", attempts)
			}
			first, retry := attempts[0], attempts[1]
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
			return stageAgentsRunning(ctx)
		}
		return nil
	})
	var out bytes.Buffer

	err := stopRun(context.Background(), run, run.stopServer, stopPeriods{unrequested: time.Hour, requested: time.Minute}, &out)

	if err != nil {
		t.Fatalf("stopRun = %v, want nil", err)
	}
	steps, _ := run.recorded()
	if want := []string{"shutdown", "shutdown", "server", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if want := "afm: shutdown: stage agents still running; waiting up to 1h0m0s more (Ctrl+C stops waiting)\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

// Ctrl+C во время длинной первой попытки обрывает её сразу, а повтор ждёт короткий срок.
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
	_, attempts := run.recorded()
	if len(attempts) != 2 {
		t.Fatalf("attempts = %+v, want two", attempts)
	}
	if first := attempts[0]; !errors.Is(first.err, context.Canceled) {
		t.Errorf("first attempt = %+v, want it cut by Ctrl+C", first)
	}
	if retry := attempts[1]; retry.doneAtStart || retry.left > wantRequested || !errors.Is(retry.err, context.DeadlineExceeded) {
		t.Errorf("retry = %+v, want the short period %s", retry, wantRequested)
	}
	if !strings.Contains(out.String(), "waiting up to 40ms more\n") {
		t.Errorf("output = %q, want the retry announced with the short period", out.String())
	}
}

// Ctrl+C во время длинного повтора тоже обрывает его сразу: третьей попытки нет, остановка идёт без дренажа.
func TestStopRun_CtrlCDuringTheLongRetryStopsWithoutWaiting(t *testing.T) {
	signal, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	run := newFakeStoppableRun(func(ctx context.Context, n int) error {
		if n == 1 {
			return stageAgentsRunning(ctx)
		}
		return untilPeriodEnds(ctx, n)
	})
	go func() {
		<-run.started
		<-run.started
		interrupt()
	}()
	var out bytes.Buffer

	err := stopRunCutByCtrlC(signal, t, run, stopPeriods{unrequested: time.Hour, requested: time.Hour}, &out)

	if !errors.Is(err, engine.ErrNotDrained) {
		t.Fatalf("stopRun = %v, want ErrNotDrained", err)
	}
	steps, attempts := run.recorded()
	if len(attempts) != 2 || !errors.Is(attempts[1].err, context.Canceled) {
		t.Fatalf("attempts = %+v, want the retry cut by Ctrl+C", attempts)
	}
	if want := []string{"shutdown", "shutdown", "server without waiting", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
}

// Повтор — только для незавершённого дренажа: другая ошибка Shutdown сразу ведёт к остановке без дренажа.
func TestStopRun_OtherShutdownErrorIsNotRetried(t *testing.T) {
	run := newFakeStoppableRun(func(context.Context, int) error { return engine.ErrClosed })
	var out bytes.Buffer

	err := stopRun(context.Background(), run, run.stopServer, stopPeriods{unrequested: time.Hour, requested: time.Minute}, &out)

	if !errors.Is(err, engine.ErrClosed) {
		t.Fatalf("stopRun = %v, want ErrClosed", err)
	}
	steps, _ := run.recorded()
	if want := []string{"shutdown", "server without waiting", "close"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if want := "afm: shutdown: engine: run closed; stopping without a drain\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

// Ошибка остановки не даёт процессу выйти с 0, но не перебивает код, который ран уже выбрал.
func TestWithStopError_KeepsTheRunsExitCode(t *testing.T) {
	stopErr := &engine.NotDrainedError{Pending: []string{"assistant"}}
	interrupted := &ExitError{Code: interruptedExitCode, Silent: true}
	cases := []struct {
		name     string
		runErr   error
		stopErr  error
		wantCode int // 0 — ошибки нет
	}{
		{name: "clean run, clean stop"},
		{name: "clean run, undrained stop", stopErr: stopErr, wantCode: 1},
		{name: "interrupted run, clean stop", runErr: interrupted, wantCode: interruptedExitCode},
		{name: "interrupted run, undrained stop", runErr: interrupted, stopErr: stopErr, wantCode: interruptedExitCode},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := withStopError(c.runErr, c.stopErr)
			if c.wantCode == 0 {
				if err != nil {
					t.Fatalf("withStopError = %v, want nil", err)
				}
				return
			}
			var exitErr *ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != c.wantCode || !exitErr.Silent {
				t.Fatalf("withStopError = %v, want a silent exit %d", err, c.wantCode)
			}
			if c.stopErr != nil && !errors.Is(err, engine.ErrNotDrained) {
				t.Errorf("withStopError = %v, want the stop's error kept for the caller", err)
			}
		})
	}
}

// --- настоящий ран: ход Assistant держит остановку ---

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

// После Ctrl+C ход Assistant, переживший прерывание, даёт один повтор со сроком 30 s; API отвечает во время повтора,
// а когда ход кончился, процесс выходит с 0, порт и журнал рана освобождены.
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
	if got, _ := runtimeState(t, fx.base()); got != runID {
		t.Fatalf("/api/runtime during the retry serves %q, want run %s", got, runID)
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

// Ход, который не кончается: ровно один повтор, затем сервер закрывается без дренажа, afm называет Assistant и
// выходит с 1 вместо 0 обычного конца core.
func TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	assistant := newHeldAssistant(t, fx)

	child := fx.startCore(t, []string{"AFM_SIDEAGENT=1"})
	child.waitOutput(t, holdingFinalState)
	assistant.startTurn(t, fx.base())

	if code := child.interrupt(t); code != 1 {
		t.Fatalf("exit code = %d, want 1; output:\n%s", code, child.out.String())
	}
	out := child.out.String()
	if n := strings.Count(out, retryAfterCtrlC); n != 1 {
		t.Errorf("the stop announced %d retries, want exactly 1:\n%s", n, out)
	}
	if !strings.Contains(out, "afm: shutdown: assistant did not finish; stopping without a drain\n") {
		t.Errorf("output does not name the Assistant as not finished:\n%s", out)
	}
	requirePortFree(t, fx.port)
}
