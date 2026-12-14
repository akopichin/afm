//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// promptLog is where the fake agent of prompt.yaml records every prompt it was given.
func (fx *modeFixture) usePromptLog() string {
	fx.t.Helper()
	path := filepath.Join(fx.root, "prompts.log")
	fx.env = append(fx.env, "AFM_IT_PROMPT_LOG="+path)
	return path
}

func TestRunTask_ReachesAgentAndRunDir(t *testing.T) {
	fx := newModeFixture(t, modeCore, "prompt.yaml", "")
	log := fx.usePromptLog()
	child := fx.start("--task", "build the thing")
	runID := fx.waitReady(child)
	fx.waitStage("build", "done")

	prompts := promptsIn(log)
	if len(prompts) != 1 || !strings.Contains(prompts[0], "flow instructions") || !strings.Contains(prompts[0], "build the thing") {
		t.Fatalf("agent prompts = %q, want one with the flow prompt and the task", prompts)
	}
	taskPath := filepath.Join(fx.runDir(runID), taskFileName)
	if raw, err := os.ReadFile(taskPath); err != nil || string(raw) != "build the thing" {
		t.Fatalf("task file = %q, %v", raw, err)
	}
	if info, err := os.Stat(taskPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("task file mode = %v, %v; want 600", info, err)
	}
}

// A run interrupted before it finished resumes with its task even though the second start has no --task.
func TestRunTask_ResumeKeepsTask(t *testing.T) {
	fx := newModeFixture(t, modeCore, "prompt.yaml", "")
	log := fx.usePromptLog()
	fx.gateImplementation()
	first := fx.start("--task", "build the thing")
	runID := fx.waitReady(first)
	waitFor(t, "the first agent prompt", func() bool { return len(promptsIn(log)) == 1 })
	first.interrupt(t)

	writeFile(t, filepath.Join(fx.releaseDir, "build"), "")
	second := fx.start()
	if got := fx.waitReady(second); got != runID {
		t.Fatalf("second start opened run %s, want the resumed %s", got, runID)
	}
	fx.waitStage("build", "done")

	prompts := promptsIn(log)
	if len(prompts) != 2 || !strings.Contains(prompts[1], "build the thing") || !strings.Contains(prompts[1], "flow instructions") {
		t.Fatalf("agent prompts = %q, want the resumed run to carry the task", prompts)
	}
}

// Every repeat cycle gets the task, and each new run directory records it.
func TestRunTask_RepeatCarriesTask(t *testing.T) {
	fx := newModeFixture(t, modeCore, "prompt-repeat.yaml", "")
	log := fx.usePromptLog()
	child := fx.start("--task", "build the thing")
	fx.waitReady(child)
	child.waitOutput(t, "flow \"core-prompt-repeat\" completed")
	waitFor(t, "two cycles", func() bool { return len(promptsIn(log)) == 2 })

	for i, prompt := range promptsIn(log) {
		if !strings.Contains(prompt, "build the thing") {
			t.Errorf("cycle %d prompt lacks the task: %q", i+1, prompt)
		}
	}
	matches, err := filepath.Glob(filepath.Join(fx.root, ".afm", "runs", "*", taskFileName))
	if err != nil || len(matches) != 2 {
		t.Errorf("task files = %v, %v; want one per cycle", matches, err)
	}
}

// Файл задачи, в который никто не пишет (FIFO), ждёт писателя уже при открытии; сигнал остановки заканчивает это
// ожидание так же, как ожидание stdin.
func TestLoadTask_StopRequestEndsTheWaitForAFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "task.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseFIFOReader(t, fifo) })
	requireStopEndsTaskWait(t, "@"+fifo, nil)
}

// releaseFIFOReader lets the read the stopped wait abandoned finish: a non-blocking writer opens only while a reader
// holds the FIFO, even one still in open(2), so the reader got its end of input once the writer fails again.
func releaseFIFOReader(t *testing.T, fifo string) {
	t.Helper()
	released := false
	waitFor(t, "the abandoned reader of the FIFO to finish", func() bool {
		w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if errors.Is(err, syscall.ENXIO) {
			return released // no reader: not in open(2) yet, or gone after its release
		}
		if err != nil {
			t.Fatal(err)
		}
		released = true
		_ = w.Close()
		return false
	})
}
