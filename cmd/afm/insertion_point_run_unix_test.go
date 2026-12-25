//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The stages a plan adds reach the readers of a running run by themselves, in the place of their insertion point, and
// the point stays out of what a person counts.
func TestAddedStagesTakeThePlaceOfTheirInsertionPoint(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no global config layer
	fx := newModeFixture(t, modeCore, "report-parity.yaml", "")
	planPipe := filepath.Join(fx.root, "plan.pipe")
	if err := syscall.Mkfifo(planPipe, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, fx.flowPath, fmt.Sprintf(`name: planned
templates:
  step:
    script: "true"
stages:
  - id: plan
    script: cat '%s' > "$(ls -d '%s'/.afm/runs/*/plan)/stages.json"
  - id: tasks
    depends_on: [plan]
    stages_from: plan/stages.json
  - id: side
    depends_on: [plan]
    script: "true"
  - id: check
    depends_on: [tasks]
    script: "true"
`, planPipe, fx.root))
	child := fx.start()
	runID := fx.waitReady(child)

	visible := func() []string {
		var ids []string
		for _, s := range sub(t, getJSON(t, fx, "/api/status"), "stages").([]any) {
			stage := s.(map[string]any)
			if hidden, _ := stage["hidden"].(bool); !hidden {
				ids = append(ids, stage["id"].(string))
			} else if stage["id"] != "tasks" || stage["stages_from"] != "plan/stages.json" {
				t.Errorf("a hidden stage that is no insertion point: %v", stage)
			}
		}
		return ids
	}
	if got, want := visible(), []string{"plan", "side", "check"}; !slices.Equal(got, want) {
		t.Errorf("stages before the insertion = %v, want %v", got, want)
	}

	// A stage put before the one that waits for the point waits for the same planned stages.
	preview := fx.mustPost("/api/run/graph/preview", `{"kind": "insert_before", "target_id": "check", "id": "extra", "command": "claude", "prompt": "p"}`)
	if want := `"depends_on":["tasks"],"planned_in":{"tasks":"plan/stages.json"}`; !strings.Contains(preview, want) {
		t.Errorf("preview = %s, want %s", preview, want)
	}

	// The author ends with this file, so the point adds the stages while the run goes on.
	if err := os.WriteFile(planPipe, []byte(`{"version": 1, "stages": [
		{"id": "first", "template": "step"},
		{"id": "second", "template": "step", "depends_on": ["first"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.waitRunStatus("finished")

	want := []string{"plan", "first", "second", "side", "check"}
	if got := visible(); !slices.Equal(got, want) {
		t.Errorf("stages after the insertion = %v, want %v", got, want)
	}
	var reported []string
	for _, s := range sub(t, reportDoc(t, fx.root, runID), "stages").([]any) {
		reported = append(reported, s.(map[string]any)["id"].(string))
	}
	if !slices.Equal(reported, want) {
		t.Errorf("stages of the report = %v, want %v", reported, want)
	}
	child.waitOutput(t, holdingFinalState)
	if code := child.interrupt(t); code != 0 {
		t.Errorf("core exit code = %d\n%s", code, child.out.String())
	}
}
