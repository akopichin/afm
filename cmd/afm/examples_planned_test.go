package main

import (
	"path/filepath"
	"testing"
)

// These are the examples the documentation shows.
func TestPlannedStagesExamples_FlowAndPlanAreValid(t *testing.T) {
	for _, name := range []string{"planned-research", "planned-code"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			// Registered after TempDir so it runs first: pack snapshots are read-only.
			t.Cleanup(func() { unlockTree(home) })
			t.Setenv("HOME", home)
			useTestTempDir(t)
			t.Setenv("AFM_IN_DOCKER", "")
			dir, err := filepath.Abs(filepath.Join("..", "..", "examples", name))
			if err != nil {
				t.Fatal(err)
			}

			f, _, err := validateFlowFile(t.Context(), filepath.Join(dir, "flow.yaml"), nil)
			if err != nil {
				t.Fatalf("flow: %v", err)
			}
			if _, err := validateStagePlan(f, filepath.Join(dir, "stages.example.json")); err != nil {
				t.Fatalf("plan: %v", err)
			}
		})
	}
}
