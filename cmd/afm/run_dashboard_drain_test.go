package main

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/gorilla/websocket"
)

// Строка удержания после результата; в паузе между циклами текст другой.
const dashboardHoldLine = "for an open tab to show the final state"

// Тесты без вкладки сокращают срок, чтобы не ждать 5 секунд.
func setDashboardExitGrace(t *testing.T, grace time.Duration) {
	t.Helper()
	prev := dashboardExitGrace
	dashboardExitGrace = grace
	t.Cleanup(func() { dashboardExitGrace = prev })
}

func dialWS(t *testing.T, base string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/ws", nil)
	if err != nil {
		t.Fatalf("dial /ws: %v", err)
	}
	return conn
}

// Запускает ран в режиме dashboard, подключает вкладку и возвращается, когда ран записал результат.
func startDashboardRunWithOpenTab(ctx context.Context, t *testing.T) *backgroundFlow {
	t.Helper()
	fx := newExitOnFailFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	f, err := flow.ParseFile(fx.flowPath)
	if err != nil {
		t.Fatal(err)
	}
	port, err := pickFreeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	noBrowser := false
	cfg := config.Config{Server: config.ServerConfig{Port: &port, OpenBrowser: &noBrowser}}

	flowRun := startBackgroundFlow(ctx, f, cfg, runOptions{launch: launchDashboard, runName: f.Name})
	base := fmt.Sprintf("http://localhost:%d", port)
	waitFor(t, "the dashboard to listen", func() bool {
		conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = conn.Close()
		}
		return err == nil
	})
	ws := dialWS(t, base)
	t.Cleanup(func() { _ = ws.Close() })
	waitFor(t, "the run to finish", func() bool {
		dirs := fx.runDirs()
		return len(dirs) == 1 && runLevelEventSoFar(filepath.Join(fx.root, ".afm", "runs", dirs[0])) == "run_finished"
	})
	return flowRun
}

// Открытая вкладка не продлевает удержание: afm останавливается через тот же срок, что и без неё.
func TestHoldAfterResult_DashboardHoldsTheSameTimeWithAnOpenTab(t *testing.T) {
	const (
		grace = 2 * time.Second
		// sawResult ставится после опроса каждые 20 мс, поэтому замер может быть чуть короче срока.
		pollSlack = 250 * time.Millisecond
		// Запас на остановку сервера; удвоенное удержание в него не укладывается.
		stopSlack = time.Second
	)
	setDashboardExitGrace(t, grace)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stdout, _ := captureOutput(t, func() {
		flowRun := startDashboardRunWithOpenTab(ctx, t)
		defer flowRun.stop(t, cancel)
		sawResult := time.Now()
		select {
		case <-flowRun.finished:
		case <-time.After(grace + 10*stopSlack):
			t.Error("afm kept the dashboard up for an open tab")
			return
		}
		held := time.Since(sawResult)
		if held < grace-pollSlack || held > grace+stopSlack {
			t.Errorf("stopped %s after the result, want a hold of %s..%s", held, grace-pollSlack, grace+stopSlack)
		}
		if flowRun.err != nil {
			t.Errorf("executeFlow = %v, want nil", flowRun.err)
		}
	})

	want := "dashboard: holding 2s for an open tab to show the final state, then stopping (Ctrl+C stops now)"
	if !strings.Contains(stdout, want) {
		t.Errorf("stdout lacks %q: %q", want, stdout)
	}
}

func TestHoldAfterResult_InterruptEndsTheDashboardHold(t *testing.T) {
	setDashboardExitGrace(t, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	captureOutput(t, func() {
		flowRun := startDashboardRunWithOpenTab(ctx, t)
		cancelled := time.Now()
		flowRun.stop(t, cancel)
		if returned := time.Since(cancelled); returned > time.Second {
			t.Errorf("executeFlow returned %s after the interrupt, want under 1s", returned)
		}
		if flowRun.err != nil {
			t.Errorf("executeFlow after Ctrl+C in the hold = %v, want nil (exit 0)", flowRun.err)
		}
	})
}

// Обе используют interCycleDrainGrace; отличается только метка сервера.
func TestHoldAfterResult_BeforeTheNextCycleHoldsTheGraceInBothModes(t *testing.T) {
	prev := interCycleDrainGrace
	interCycleDrainGrace = 20 * time.Millisecond
	t.Cleanup(func() { interCycleDrainGrace = prev })
	for _, c := range []struct {
		launch launchMode
		want   string
	}{
		{launchCore, "  api: holding 20ms before the next cycle\n"},
		{launchDashboard, "  dashboard: holding 20ms before the next cycle\n"},
	} {
		start := time.Now()
		out, _ := captureOutput(t, func() { holdAfterResult(context.Background(), c.launch, true) })

		if out != c.want {
			t.Errorf("%s: output = %q, want %q", c.launch, out, c.want)
		}
		if took := time.Since(start); took < interCycleDrainGrace {
			t.Errorf("%s: held %s, want %s", c.launch, took, interCycleDrainGrace)
		}
	}
}
