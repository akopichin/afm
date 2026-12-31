package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/testenv"
)

// Selects a fixture and runs check in a child test process.
const afmExitTestChildEnv = "AFM_EXIT_TEST_CHILD"

// JSON array of runMain arguments for the child, so a test can send it a real SIGINT.
const afmRunTestChildArgsEnv = "AFM_RUN_TEST_CHILD_ARGS"

// Маркер контейнера выключил бы Docker-режим у дочернего afm.
const afmRunTestHostEnv = "AFM_RUN_TEST_HOST"

// SIGKILL движка приходит через 15s после SIGINT: ход «не кончается» только при сроке короче.
const afmRunTestRequestedDrainEnv = "AFM_RUN_TEST_REQUESTED_DRAIN_PERIOD"

func TestMain(m *testing.M) {
	// Агенты живут в группе-якоре; без него их потомки переживали бы тест.
	if host.Bootstrap(os.Args) {
		return
	}
	if raw := os.Getenv(afmRunTestChildArgsEnv); raw != "" {
		var args []string
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(9) //nolint:revive // deliberate custom exit code, see comment above
		}
		_ = os.Unsetenv(afmRunTestChildArgsEnv) // the run's own children must not re-enter this branch
		if raw := os.Getenv(afmRunTestRequestedDrainEnv); raw != "" {
			period, err := time.ParseDuration(raw)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(9) //nolint:revive // deliberate custom exit code, see comment above
			}
			runStopPeriods.requested = period
		}
		if os.Getenv(afmRunTestHostEnv) != "" {
			config.SwapContainerMarkerPresent(func() bool { return false })
		}
		os.Exit(runMain(args)) //nolint:revive // deliberate custom exit code, see comment above
		return
	}
	if dir := os.Getenv(afmExitTestChildEnv); dir != "" {
		if err := os.Chdir(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(9) //nolint:revive // deliberate custom exit code, see comment above
		}
		os.Exit(runMain([]string{"check"})) //nolint:revive // deliberate custom exit code, see comment above
		return
	}
	// Runs publish themselves under ~/.afm/active-runs; tests must not use the developer's registry.
	cleanup := testenv.Isolate()
	defer cleanup()
	m.Run()
}

func TestExitError_ProcessExitCode(t *testing.T) {
	dir := t.TempDir()
	runDir := filepath.Join(dir, ".afm", "runs", "flow-20260101-120000")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}

	tr := state.Transition{
		Seq: 1, Time: time.Now(), StageID: cmdInit,
		From: state.StatusPending, To: state.StatusDone, Event: "test_setup",
	}
	data, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), data, 0644); err != nil {
		t.Fatal(err)
	}
	// Newline-terminated invalid line: ErrCorruptUsage, not a torn tail.
	if err := os.WriteFile(filepath.Join(runDir, "usage.jsonl"), []byte("not valid json\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0]) //nolint:gosec // G702: os.Args[0] here is the test binary itself
	cmd.Env = append(os.Environ(), afmExitTestChildEnv+"="+dir)
	runErr := cmd.Run()

	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		t.Fatalf("expected the subprocess to exit non-zero via *exec.ExitError, got err=%v", runErr)
	}
	if got := exitErr.ExitCode(); got != 3 {
		t.Fatalf("subprocess exit code = %d, want 3", got)
	}
}

func TestRunMain_ExitErrorSilentSuppressesPrinting(t *testing.T) {
	prev := rootDir
	t.Cleanup(func() { rootDir = prev })

	dir := t.TempDir()
	runDir := filepath.Join(dir, ".afm", "runs", "flow-20260101-120000")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "usage.jsonl"), []byte("not valid json\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tr := state.Transition{
		Seq: 1, Time: time.Now(), StageID: cmdInit,
		From: state.StatusPending, To: state.StatusDone, Event: "test_setup",
	}
	data, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), append(data, '\n'), 0644); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if got := runMain([]string{"check", "--dir", dir}); got != 3 {
			t.Errorf("runMain([\"check\"]) with a corrupt ledger = %d, want 3", got)
		}
	})
	if got := out; got == "" {
		t.Error("expected check's own stdout table even on a corrupt ledger, got empty output")
	}
}

// Exit 130 is silent: main prints no usage.
func TestRunExitError_InterruptIsNotAUsageError(t *testing.T) {
	interrupted, cancel := context.WithCancel(context.Background())
	cancel()
	var exitErr *host.ExitError
	if err := runExitError(interrupted, context.Canceled, ""); !errors.As(err, &exitErr) || !exitErr.Silent || exitErr.Code != interruptedExitCode {
		t.Fatalf("interrupted run error = %v, want a silent ExitError with code %d", err, interruptedExitCode)
	}

	boom := errors.New("boom")
	if err := runExitError(context.Background(), boom, ""); !errors.Is(err, boom) || errors.As(err, &exitErr) {
		t.Fatalf("failed run error = %v, want the wrapped run error", err)
	}
}
