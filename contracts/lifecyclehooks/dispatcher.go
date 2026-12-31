package lifecyclehooks

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// FlushTimeout: ожидание опустошения очередей при завершении рана.
const FlushTimeout = 10 * time.Second

// Отстающий хук при полной очереди теряет доставки: они best-effort.
const hookQueueSize = 256

// DispatcherOptions: OnError получает финальные сбои доставки и переполнения очереди.
type DispatcherOptions struct {
	Config  DispatcherConfig
	Hooks   []RegisteredHook
	LogDir  string
	RunFunc func(ctx context.Context, h Hook, cfg DispatcherConfig, p Payload, logPath string) error
	OnError func(hookID, eventID string, err error)
}

type delivery struct {
	eventID string
	payload Payload
}

// Dispatcher: по воркеру на хук: разные хуки работают параллельно.
type Dispatcher struct {
	cfg     DispatcherConfig
	hooks   []RegisteredHook
	logDir  string
	runFn   func(ctx context.Context, h Hook, cfg DispatcherConfig, p Payload, logPath string) error
	onError func(hookID, eventID string, err error)

	ctx    context.Context
	cancel context.CancelFunc
	queues []chan delivery
	wg     sync.WaitGroup
	sent   atomic.Int64
	done   atomic.Int64

	// Emit шлёт под RLock, Stop закрывает каналы под Lock; Emit после Stop: no-op.
	mu      sync.RWMutex
	stopped bool
}

// New создаёт dispatcher; воркеры запускает Start.
func New(opts DispatcherOptions) *Dispatcher {
	runFn := opts.RunFunc
	if runFn == nil {
		runFn = runCommand
	}
	return &Dispatcher{
		cfg:     opts.Config,
		hooks:   opts.Hooks,
		logDir:  opts.LogDir,
		runFn:   runFn,
		onError: opts.OnError,
	}
}

// Start запускает воркеров; вызывать один раз.
func (d *Dispatcher) Start() {
	d.ctx, d.cancel = context.WithCancel(context.Background())
	d.queues = make([]chan delivery, len(d.hooks))
	for i, rh := range d.hooks {
		d.queues[i] = make(chan delivery, hookQueueSize)
		d.wg.Add(1)
		go d.worker(d.ctx, rh, d.queues[i])
	}
}

// Emit не блокирует: при полной очереди хука доставка дропается с отчётом в OnError.
func (d *Dispatcher) Emit(ev Event) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.stopped || len(d.hooks) == 0 {
		return
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	eventID := d.eventID(ev)
	for i, rh := range d.hooks {
		if !rh.MatchesEvent(ev) {
			continue
		}
		// Data и Stage ссылочные: общий payload делили бы воркеры.
		dl := delivery{eventID: eventID, payload: BuildPayload(d.cfg, ev, eventID)}
		select {
		case d.queues[i] <- dl:
			d.sent.Add(1)
		default:
			d.reportError(rh.Hook.ID, eventID, fmt.Errorf("hook queue overflow (%d pending), delivery dropped", hookQueueSize))
		}
	}
}

// FSM-переходы несут durable seq, flow-события уникальны в ране, прочие stage-события best-effort.
func (d *Dispatcher) eventID(ev Event) string {
	switch {
	case ev.Seq > 0:
		return fmt.Sprintf("%s:transition:%d:%s", d.cfg.RunID, ev.Seq, ev.Type)
	case ev.StageID == "":
		return fmt.Sprintf("%s:flow:%s", d.cfg.RunID, ev.Type)
	case ev.Key != "":
		return fmt.Sprintf("%s:%s:%s:%s", d.cfg.RunID, ev.StageID, ev.Key, ev.Type)
	default:
		return fmt.Sprintf("%s:%s:%s", d.cfg.RunID, ev.StageID, ev.Type)
	}
}

func (d *Dispatcher) worker(ctx context.Context, rh RegisteredHook, q <-chan delivery) {
	defer d.wg.Done()
	for dl := range q {
		logPath := filepath.Join(d.logDir, rh.Hook.ID+".log")
		if err := d.runFn(ctx, rh.Hook, d.cfg, dl.payload, logPath); err != nil && ctx.Err() == nil {
			d.reportError(rh.Hook.ID, dl.eventID, err)
		}
		d.done.Add(1)
	}
}

// Flush ждёт доставки не дольше timeout; true: очереди пусты.
func (d *Dispatcher) Flush(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for d.sent.Load() != d.done.Load() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

// Stop идемпотентен.
func (d *Dispatcher) Stop() {
	d.mu.Lock()
	if d.stopped || d.cancel == nil {
		d.mu.Unlock()
		return
	}
	d.stopped = true
	for _, q := range d.queues {
		close(q)
	}
	cancel := d.cancel
	d.mu.Unlock()
	cancel()
	d.wg.Wait()
}

func (d *Dispatcher) reportError(hookID, eventID string, err error) {
	if d.onError == nil {
		return
	}
	d.onError(hookID, eventID, err)
}
