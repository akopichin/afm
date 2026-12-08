package main

import (
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/contracts/state"
)

// TestApproveWrongFlowBug — интеграционный тест: approve для stage одного флоу
// не должен промахиваться по state.json другого флоу, который новее.
func TestApproveWrongFlowBug(t *testing.T) {
	chdirTemp(t)

	// flow-b запущен позже
	makeRunState(t, "flow-b-20260101-120000", "b-stage", state.StatusAwaitingApproval)

	// flow-a запущен раньше, содержит "a-stage" в awaiting_approval
	makeRunState(t, "flow-a-20260101-100000", "a-stage", state.StatusAwaitingApproval)

	cmd := newApproveCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"a-stage"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("approve a-stage: %v", err)
	}

	// Проверяем что статус в flow-a обновился
	runDir := filepath.Join(".afm", "runs", "flow-a-20260101-100000")
	rs := loadRunState(t, runDir)
	if rs.Stages["a-stage"].Status != state.StatusReady {
		t.Errorf("ожидался статус ready, получили: %v", rs.Stages["a-stage"].Status)
	}
}
