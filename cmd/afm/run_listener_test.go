package main

import (
	"context"
	"net"
	"net/http"
	"testing"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/server"
)

// Сокет --listen-any-port живёт весь процесс: каждый цикл repeat служит на нём, а между циклами порт не свободен и не
// может достаться другому процессу.

func listenAnyLoopbackPort(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestCycleLoop_EveryCycleServesTheProcessListener(t *testing.T) {
	fx := newCycleFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{repeat: "{max_cycles: 3}"}))
	ln := listenAnyLoopbackPort(t)
	var served []bool
	prev := executeCycle
	executeCycle = func(_ context.Context, _ *flow.Flow, _ config.Config, _ []lifecyclehooks.RegisteredHook, opts runOptions) (cycleResult, error) {
		served = append(served, opts.listener == ln)
		opts.afterRun() // as executeFlow after a successful run: it decides the next cycle
		return cycleResult{RunID: "r" + string(rune('0'+len(served))), Completed: true}, nil
	}
	t.Cleanup(func() { executeCycle = prev })
	f, err := flow.ParseFile(fx.flowPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testCycleConfig()
	l := fx.loop(cfg)
	l.listener = ln

	var runErr error
	_, _ = captureOutput(t, func() { _, runErr = l.run(context.Background(), f, combineRunHooks(cfg, f)) })

	if runErr != nil {
		t.Fatalf("run = %v", runErr)
	}
	if len(served) != 3 || !served[0] || !served[1] || !served[2] {
		t.Fatalf("cycles given the process listener = %v, want all three", served)
	}
}

// Остановленный сервер цикла оставляет порт за процессом, а сервер следующего цикла отвечает на том же сокете.
func TestStartServerOn_PortStaysBoundBetweenCycles(t *testing.T) {
	ln := listenAnyLoopbackPort(t)
	port := ln.Addr().(*net.TCPAddr).Port
	cfg := config.Config{Server: config.ServerConfig{Port: &port}}

	first, url, err := startServerOn(cfg, server.Config{RedactSecrets: testenv.RedactSecrets}, launchCore, false, ln)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := getBody(t, url+"/api/runtime"); code != http.StatusOK {
		t.Fatalf("first cycle: GET /api/runtime = %d", code)
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	if other, err := net.Listen("tcp", ln.Addr().String()); err == nil {
		_ = other.Close()
		t.Fatal("another listener took the port between cycles")
	}

	second, url, err := startServerOn(cfg, server.Config{RedactSecrets: testenv.RedactSecrets}, launchCore, false, ln)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if code, _ := getBody(t, url+"/api/runtime"); code != http.StatusOK {
		t.Fatalf("second cycle: GET /api/runtime = %d", code)
	}
}
