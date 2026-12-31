package main

import (
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/contracts/state"
)

// approve не должен промахиваться по state.json другого, более нового флоу.
func TestApproveWrongFlowBug(t *testing.T) {
	chdirTemp(t)

	makeRunState(t, "flow-b-20260101-120000", "b-stage", state.StatusAwaitingApproval)

	makeRunState(t, "flow-a-20260101-100000", "a-stage", state.StatusAwaitingApproval)

	cmd := newApproveCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"a-stage"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("approve a-stage: %v", err)
	}

	runDir := filepath.Join(".afm", "runs", "flow-a-20260101-100000")
	rs := loadRunState(t, runDir)
	if rs.Stages["a-stage"].Status != state.StatusReady {
		t.Errorf("ожидался статус ready, получили: %v", rs.Stages["a-stage"].Status)
	}
}
