package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/state"
)

const flagFeedback = "--feedback"

// chdirTemp switches the working directory to a temp dir and restores it after the test.
func chdirTemp(t *testing.T) string {
	t.Helper()
	// t.Chdir записывает путь в $PWD, а os.Getwd отдаёт $PWD: переходим по реальному пути (на macOS /var -> /private/var).
	realDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(realDir)
	return realDir
}

// chdirTemp keeps os.Getwd and $PWD, which child processes inherit, on the returned real path even when the
// temp root is a symlink (macOS /var), and restores both after the test.
func TestChdirTemp_MovesGetwdAndPWDTogetherAndRestores(t *testing.T) {
	root := t.TempDir()
	realRoot := filepath.Join(root, "real")
	if err := os.Mkdir(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", link)
	wdBefore, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pwdBefore := os.Getenv("PWD")

	t.Run("switched", func(t *testing.T) {
		dir := chdirTemp(t)
		if wd, err := os.Getwd(); err != nil || wd != dir {
			t.Errorf("os.Getwd() = %q, %v; want %q", wd, err, dir)
		}
		if pwd := os.Getenv("PWD"); pwd != dir {
			t.Errorf("$PWD = %q, want %q", pwd, dir)
		}
	})

	if wd, err := os.Getwd(); err != nil || wd != wdBefore {
		t.Errorf("after the test os.Getwd() = %q, %v; want %q", wd, err, wdBefore)
	}
	if pwd := os.Getenv("PWD"); pwd != pwdBefore {
		t.Errorf("after the test $PWD = %q, want %q", pwd, pwdBefore)
	}
}

// makeRunState creates .afm/runs/{runName}/events.jsonl with a single transition into status for stageID.
func makeRunState(t *testing.T, runName, stageID string, status state.StageStatus) string {
	t.Helper()
	runDir := filepath.Join(".afm", "runs", runName)
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	tr := state.Transition{
		Seq:     1,
		Time:    time.Now(),
		StageID: stageID,
		From:    state.StatusPending,
		To:      status,
		Event:   "test_setup",
	}
	data, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), data, 0644); err != nil {
		t.Fatal(err)
	}
	return runDir
}

// loadRunState reads state.json from a run directory.
func loadRunState(t *testing.T, runDir string) *state.RunState {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(runDir, "state.json"))
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}
	var rs state.RunState
	if err := json.Unmarshal(data, &rs); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	return &rs
}

// TestReviseSavesFeedback verifies that the revise command saves feedback
// to the stage directory and sets the status to revising.
func TestReviseSavesFeedback(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusAwaitingApproval)

	// Create stage directory with a plan
	stageDir := filepath.Join(runDir, cmdInit)
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "plan.md"), []byte("# Plan\n\nstep 1"), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := newReviseCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{flagFeedback, "add rollback section", cmdInit})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("revise: %v", err)
	}

	// Check feedback file was created
	data, err := os.ReadFile(filepath.Join(stageDir, "feedback.md"))
	if err != nil {
		t.Fatalf("read feedback: %v", err)
	}
	if !strings.Contains(string(data), "add rollback section") {
		t.Errorf("feedback file should contain feedback text, got: %s", string(data))
	}

	// Check status changed to revising
	rs := loadRunState(t, runDir)
	if rs.Stages[cmdInit].Status != state.StatusRevising {
		t.Errorf("expected status revising, got: %v", rs.Stages[cmdInit].Status)
	}
}

// TestReviseRequiresAwaitingApproval verifies that revise fails
// if the stage is not in awaiting_approval status.
func TestReviseRequiresAwaitingApproval(t *testing.T) {
	chdirTemp(t)

	makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)

	cmd := newReviseCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{flagFeedback, "fix it", cmdInit})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for non-awaiting_approval stage")
	}
	if !strings.Contains(err.Error(), "not awaiting_approval") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestReviseEmptyFeedbackReturnsError verifies that revise fails
// when no feedback is provided.
func TestReviseEmptyFeedbackReturnsError(t *testing.T) {
	chdirTemp(t)

	makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusAwaitingApproval)

	cmd := newReviseCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{cmdInit})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for empty feedback")
	}
	if !strings.Contains(err.Error(), "feedback is required") {
		t.Errorf("unexpected error: %v", err)
	}
}
