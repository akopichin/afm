package main

import (
	"path/filepath"
	"testing"
)

// The planned stages examples are what the documentation shows: each flow is valid and so is the plan beside it.
func TestPlannedStagesExamples_FlowAndPlanAreValid(t *testing.T) {
	for _, name := range []string{"planned-research", "planned-code"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			// Registered after the TempDir so it runs first: the snapshots of the packs are read-only.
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
