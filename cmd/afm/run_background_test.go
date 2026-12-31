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

// Остановить до восстановления os.Stdout, иначе startServerOn пишет в подменённый файл.
type backgroundFlow struct {
	finished chan struct{}
	err      error // виден после закрытия finished
}

func startBackgroundFlow(ctx context.Context, f *flow.Flow, cfg config.Config, opts runOptions) *backgroundFlow {
	b := &backgroundFlow{finished: make(chan struct{})}
	go func() {
		defer close(b.finished)
		_, b.err = executeFlow(ctx, f, cfg, nil, opts)
	}()
	return b
}

// Вызывай через defer, чтобы шло и при Fatal.
func (b *backgroundFlow) stop(t *testing.T, cancel context.CancelFunc) {
	t.Helper()
	cancel()
	select {
	case <-b.finished:
	case <-time.After(loopTestTimeout):
		t.Error("executeFlow did not return after cancel")
	}
}

// Ран ещё пишет: нет файла, пустой или оборванный хвост, не ошибка.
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

// Уровня рана, не стадии.
func lastRunLevelEvent(t *testing.T, runDir string) string {
	t.Helper()
	readEvents(t, runDir) // журнал обязан читаться целиком
	return runLevelEventSoFar(runDir)
}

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
