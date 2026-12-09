package main

import (
	"path/filepath"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/state"
)

func TestApproveErrRunLockedMessage(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusAwaitingApproval)

	lock, err := implstate.TryLockRun(runDir)
	if err != nil {
		t.Fatalf("TryLockRun: %v", err)
	}
	defer lock.Close()

	_, err = runOffline(t, newApproveCmd(), []string{cmdInit}...)
	if err == nil {
		t.Fatal("expected error while run is locked by another process")
	}
	if !strings.Contains(err.Error(), "run "+filepath.Base(runDir)+" is active") {
		t.Errorf("expected friendly ErrRunLocked message, got: %v", err)
	}
}

// TestRetryErrRunLockedMessage is the retry.go analogue of
// TestApproveErrRunLockedMessage above.
func TestRetryErrRunLockedMessage(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusFailed)

	lock, err := implstate.TryLockRun(runDir)
	if err != nil {
		t.Fatalf("TryLockRun: %v", err)
	}
	defer lock.Close()

	_, err = runOffline(t, newRetryCmd(), []string{cmdInit}...)
	if err == nil {
		t.Fatal("expected error while run is locked by another process")
	}
	if !strings.Contains(err.Error(), "run "+filepath.Base(runDir)+" is active") {
		t.Errorf("expected friendly ErrRunLocked message, got: %v", err)
	}
}

// TestReviseErrRunLockedMessage is the revise.go analogue of
// TestApproveErrRunLockedMessage above.
func TestReviseErrRunLockedMessage(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusAwaitingApproval)

	lock, err := implstate.TryLockRun(runDir)
	if err != nil {
		t.Fatalf("TryLockRun: %v", err)
	}
	defer lock.Close()

	_, err = runOffline(t, newReviseCmd(), []string{flagFeedback, "fix it", cmdInit}...)
	if err == nil {
		t.Fatal("expected error while run is locked by another process")
	}
	if !strings.Contains(err.Error(), "run "+filepath.Base(runDir)+" is active") {
		t.Errorf("expected friendly ErrRunLocked message, got: %v", err)
	}
}
