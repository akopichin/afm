package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/akopichin/afm/pkg/runregistry"
)

const (
	listenHost      = "127.0.0.1"
	shutdownTimeout = 5 * time.Second
	retentionEvery  = 30 * time.Second
	headerReadLimit = 10 * time.Second
	DefaultPort     = 8100
	mcpPath         = "/mcp"
)

type Options struct {
	// Defaults: ~/.afm/serve and ~/.afm/active-runs.
	StateDir    string
	RegistryDir string
	Config      Config
	Binary      string
	Env         []string
	Groups      HostGroups
	Port        int
	Version     string
	Log         io.Writer
}

// Closing App releases the lock and stops serving; the runs keep running.
type App struct {
	opts      Options
	host      *Host
	listener  net.Listener
	launcher  *Launcher
	inventory *Inventory
	sessions  *Sessions
	control   *Controller
	gateway   *Gateway
	http      *http.Server
}

// Open takes the state lock, adopts in-flight launches and binds loopback; a second host gets *LockedError.
func Open(opts Options) (*App, error) {
	home, err := os.UserHomeDir()
	if err != nil && (opts.StateDir == "" || opts.RegistryDir == "") {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	if opts.StateDir == "" {
		opts.StateDir, _ = DefaultDir()
	}
	if opts.RegistryDir == "" {
		opts.RegistryDir = runregistry.Dir(home)
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	host, err := AcquireHost(opts.StateDir, os.Getpid(), time.Now())
	if err != nil {
		return nil, err
	}
	a := &App{opts: opts, host: host}
	if err := a.assemble(); err != nil {
		host.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) assemble() error {
	opts := a.opts
	discovery := &Discovery{RegistryDir: opts.RegistryDir, Now: time.Now}
	a.inventory = &Inventory{Host: a.host, Discovery: discovery, Now: time.Now}
	a.sessions = &Sessions{}
	a.launcher = NewLauncher(LauncherConfig{
		Host: a.host, Config: opts.Config, Discovery: discovery, Binary: opts.Binary, Env: opts.Env,
		Groups: opts.Groups.Child.Names(),
	})
	a.control = &Controller{Host: a.host, Runs: a.inventory, Status: a.sessions, ReleaseAfter: opts.Config.Retention.ReleaseAfter}
	// Reaped before any launch is watched again, so no watcher sees a half-reaped registry.
	if err := a.reapExited(discovery); err != nil {
		return fmt.Errorf("scan registry: %w", err)
	}
	// Before Recover, which then removes the forgotten launches' prompt files with the other orphans.
	a.forgetEndedLaunches()
	if err := a.launcher.Recover(); err != nil {
		return fmt.Errorf("recover launches: %w", err)
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(listenHost, strconv.Itoa(opts.Port)))
	if err != nil {
		a.launcher.Close()
		return fmt.Errorf("listen: %w", err)
	}
	a.listener = listener
	if err := a.host.SetEndpoint("http://" + listener.Addr().String() + mcpPath); err != nil {
		a.launcher.Close()
		_ = listener.Close()
		return err
	}
	a.gateway = NewGateway(GatewayConfig{
		Inventory: a.inventory, Launcher: a.launcher, Controller: a.control, Sessions: a.sessions,
		Groups: opts.Groups, Version: opts.Version,
	})
	mux := http.NewServeMux()
	mux.Handle(mcpPath, a.gateway.Handler())
	// No WriteTimeout: MCP responses stream for as long as a forwarded wait lasts.
	a.http = &http.Server{Handler: mux, ReadHeaderTimeout: headerReadLimit}
	return nil
}

// Saves what records and endpoints show before removing gone ones; an unsaved record stays for the next start.
func (a *App) reapExited(d *Discovery) error {
	// Read before the scan, so a record is merged against what the host knew before it.
	receipts, err := a.host.Receipts()
	var attached []Attached
	if err == nil {
		attached, err = a.host.LoadAttached()
	}
	if err != nil {
		a.logf("kept every registry record: the host state is unreadable: %v\n", err)
		return nil
	}
	observed, err := d.Scan(context.Background())
	if err != nil {
		return err
	}
	keep := func(obs Observation) error { return a.inventory.keepObserved(obs, receipts, attached) }
	for _, obs := range observed {
		// Saved before the recheck: an exiting process may unlink its record first.
		if err := keep(obs); err != nil {
			a.logf("could not save the runs of %s: %v\n", obs.Record.RunID, err)
			continue
		}
		removed, err := d.Reap(context.Background(), obs, keep)
		switch {
		case err != nil:
			a.logf("kept the record of exited run %s: %v\n", obs.Record.RunID, err)
		case removed:
			a.logf("removed the record of exited run %s\n", obs.Record.RunID)
		default:
		}
	}
	return nil
}

func (a *App) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(a.opts.Log, format, args...) // a log that cannot be written is not worth failing for
}

func (a *App) Endpoint() string { return "http://" + a.listener.Addr().String() + mcpPath }

// Graceful shutdown: sessions close, the lock is released, runs are left alone.
func (a *App) Serve(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- a.http.Serve(a.listener) }()
	retentionDone := a.startRetention(ctx, retentionEvery)

	var serveErr error
	select {
	case serveErr = <-errs:
	case <-ctx.Done():
	}
	stop()
	<-retentionDone
	// Streams must end first or Shutdown waits for them.
	a.gateway.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := a.http.Shutdown(shutdownCtx)
	a.launcher.Close()
	closeErr := a.host.Close()
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, err, closeErr)
}

func (a *App) startRetention(ctx context.Context, every time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.forgetEndedLaunches()
				a.releaseFinished(ctx)
			}
		}
	}()
	return done
}

// A pass that cannot read the run registry removes nothing.
func (a *App) forgetEndedLaunches() {
	if _, err := runregistry.List(a.opts.RegistryDir); err != nil {
		a.logf("kept every ended launch: the run registry is unreadable: %v\n", err)
		return
	}
	pruned, err := a.host.pruneEndedLaunches(time.Now())
	for _, launchID := range pruned {
		a.logf("forgot launch %s, which ended long ago\n", launchID)
	}
	if err != nil {
		a.logf("could not forget every ended launch: %v\n", err)
	}
}

func (a *App) releaseFinished(ctx context.Context) {
	if a.control.ReleaseAfter <= 0 {
		return
	}
	views, err := a.inventory.List(ctx)
	if err != nil {
		return
	}
	for _, runID := range a.control.Sweep(ctx, views) {
		a.logf("released finished run %s after %s\n", runID, a.control.ReleaseAfter)
	}
}

func (a *App) Close() error {
	a.launcher.Close()
	_ = a.listener.Close()
	return a.host.Close()
}
