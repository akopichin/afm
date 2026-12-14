package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
)

// backgroundFlow — executeFlow в горутине, которую владелец обязан остановить до восстановления os.Stdout,
// иначе startServerOn пишет в уже подменённый файл.
type backgroundFlow struct {
	finished chan struct{}
	err      error // результат executeFlow, виден после закрытия finished
}

func startBackgroundFlow(ctx context.Context, f *flow.Flow, cfg config.Config, opts runOptions) *backgroundFlow {
	b := &backgroundFlow{finished: make(chan struct{})}
	go func() {
		defer close(b.finished)
		_, b.err = executeFlow(ctx, f, cfg, nil, opts)
	}()
	return b
}

// stop отменяет контекст и ждёт возврата executeFlow; вызывай через defer, чтобы это шло и при Fatal.
func (b *backgroundFlow) stop(t *testing.T, cancel context.CancelFunc) {
	t.Helper()
	cancel()
	select {
	case <-b.finished:
	case <-time.After(loopTestTimeout):
		t.Error("executeFlow did not return after cancel")
	}
}

// eventsSoFar читает журнал, который ран ещё пишет: нет файла, пустой или оборванный хвост — не ошибка.
func eventsSoFar(runDir string) []state.Transition {
	data, err := os.ReadFile(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		return nil
	}
	var out []state.Transition
	for _, line := range strings.Split(string(data), "\n") {
		var tr state.Transition
		if json.Unmarshal([]byte(line), &tr) == nil {
			out = append(out, tr)
		}
	}
	return out
}

// lastRunLevelEvent возвращает последнее событие уровня рана (не стадии) из завершённого журнала.
func lastRunLevelEvent(t *testing.T, runDir string) string {
	t.Helper()
	readEvents(t, runDir) // журнал обязан читаться целиком
	return runLevelEventSoFar(runDir)
}

// runLevelEventSoFar — то же для журнала, который ран ещё пишет.
func runLevelEventSoFar(runDir string) string {
	last := ""
	for _, tr := range eventsSoFar(runDir) {
		switch tr.Event {
		case "run_started", "run_finished", "run_failed", "run_interrupted":
			last = tr.Event
		default:
		}
	}
	return last
}
