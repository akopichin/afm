// Package assistantstest даёт fake-runner и фикстуры ответа помощника без вызова модели.
//
// ScriptedRunner повторяет сигнатуру RunAgent, не импортируя pkg/executor.
package assistantstest

import (
	"context"
	"time"
)

// toolText: так pkg/executor помечает финальную прозу хода.
const toolText = "text"

// Action: вызов инструмента, как в executor.Config.OnAction.
type Action struct {
	Tool   string
	Detail string
}

// Step: один шаг сценария; приоритет Fail > Action > Result. Delay ждётся через Clock до публикации.
type Step struct {
	Delay  time.Duration
	Action *Action
	Fail   error
	Result string
}

// Clock позволяет тестам не зависеть от wall-clock; зовётся только при Delay > 0.
type Clock interface {
	// Sleep ждёт d или отмены ctx и возвращает ctx.Err().
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

type ScriptedRunner struct {
	steps []Step

	// По умолчанию настоящее время.
	Clock Clock
	// OnAction зовётся синхронно; nil отключает публикацию.
	OnAction func(tool, detail string)
}

func NewScriptedRunner(steps ...Step) *ScriptedRunner {
	cp := make([]Step, len(steps))
	copy(cp, steps)
	return &ScriptedRunner{steps: cp, Clock: realClock{}}
}

// RunAgent проигрывает шаги; сигнатура как у sideagent.AgentRunner, аргументы не используются.
func (r *ScriptedRunner) RunAgent(ctx context.Context, _, _, _, _ string) error {
	for _, step := range r.steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if step.Delay > 0 {
			if err := r.Clock.Sleep(ctx, step.Delay); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		switch {
		case step.Fail != nil:
			return step.Fail
		case step.Action != nil:
			if r.OnAction != nil {
				r.OnAction(step.Action.Tool, step.Action.Detail)
			}
		case step.Result != "":
			if r.OnAction != nil {
				r.OnAction(toolText, step.Result)
			}
		default:
		}
	}
	return nil
}
