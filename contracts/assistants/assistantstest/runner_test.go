package assistantstest

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeClock не ждёт, тесты не зависят от wall-clock.
type fakeClock struct{}

func (fakeClock) Sleep(ctx context.Context, _ time.Duration) error {
	return ctx.Err()
}

type recordedAction struct{ tool, detail string }

func TestScriptedRunner_EmitsActionsInOrder(t *testing.T) {
	r := NewScriptedRunner(
		Step{Action: &Action{Tool: "Bash", Detail: "ls -la"}},
		Step{Action: &Action{Tool: "Read", Detail: "main.go"}},
		Step{Result: "done"},
	)
	r.Clock = fakeClock{}

	var got []recordedAction
	r.OnAction = func(tool, detail string) {
		got = append(got, recordedAction{tool, detail})
	}

	if err := r.RunAgent(context.Background(), "claude", "stage-1", "prompt", "log.txt"); err != nil {
		t.Fatalf("RunAgent err = %v", err)
	}

	want := []recordedAction{
		{"Bash", "ls -la"},
		{"Read", "main.go"},
		{toolText, "done"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d actions, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("action[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestScriptedRunner_RespectsContextCancel(t *testing.T) {
	r := NewScriptedRunner(
		Step{Action: &Action{Tool: "Bash", Detail: "step-1"}},
		Step{Action: &Action{Tool: "Bash", Detail: "step-2"}},
	)
	r.Clock = fakeClock{}

	ctx, cancel := context.WithCancel(context.Background())
	var got []recordedAction
	r.OnAction = func(tool, detail string) {
		got = append(got, recordedAction{tool, detail})
		cancel() // отменяем между первым и вторым шагом
	}

	err := r.RunAgent(ctx, "claude", "stage-1", "prompt", "log.txt")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunAgent err = %v, want context.Canceled", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d actions, want 1 (tail must not be published): %+v", len(got), got)
	}
	if got[0].detail != "step-1" {
		t.Fatalf("got[0] = %+v, want step-1", got[0])
	}
}

func TestScriptedRunner_Fails(t *testing.T) {
	sentinel := errors.New("boom")
	r := NewScriptedRunner(
		Step{Action: &Action{Tool: "Bash", Detail: "step-1"}},
		Step{Fail: sentinel},
		Step{Action: &Action{Tool: "Bash", Detail: "never-reached"}},
	)
	r.Clock = fakeClock{}

	var got []recordedAction
	r.OnAction = func(tool, detail string) {
		got = append(got, recordedAction{tool, detail})
	}

	err := r.RunAgent(context.Background(), "claude", "stage-1", "prompt", "log.txt")
	if !errors.Is(err, sentinel) {
		t.Fatalf("RunAgent err = %v, want sentinel %v", err, sentinel)
	}
	if len(got) != 1 {
		t.Fatalf("got %d actions, want 1 (step after Fail must not be published): %+v", len(got), got)
	}
}
