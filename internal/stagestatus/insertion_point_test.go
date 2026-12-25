package stagestatus_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
)

// A point is hidden only on its ordinary way: where it stands, nothing else says why the run does not go on.
func TestProjectHidesAPointUnlessItStands(t *testing.T) {
	hidden := map[state.StageStatus]bool{
		state.StatusPending: true, state.StatusReady: true, state.StatusRunning: true, state.StatusDone: true,
		state.StatusFailed: false, state.StatusPaused: false, state.StatusHookFailed: false,
	}
	for status, want := range hidden {
		rs := runWith("a", state.StageState{Status: status})
		point := stagestatus.Project(rs, "a", stagestatus.Settings{StagesFrom: "plan/stages.json"})
		if point.Hidden != want {
			t.Errorf("a point in %s: hidden = %v, want %v", status, point.Hidden, want)
		}
		if point.StagesFrom != "plan/stages.json" {
			t.Errorf("a point in %s: stages_from = %q", status, point.StagesFrom)
		}
		if stagestatus.Project(rs, "a", stagestatus.Settings{}).Hidden {
			t.Errorf("an ordinary stage in %s is hidden", status)
		}
	}
}

// savedRun is a run directory with the given stage registry; "" writes none.
func savedRun(t *testing.T, registry string) string {
	t.Helper()
	runDir := t.TempDir()
	if registry != "" {
		if err := os.WriteFile(filepath.Join(runDir, "graph_registry.json"), []byte(registry), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return runDir
}

func TestHiddenPointsOfASavedRun(t *testing.T) {
	const registry = `[{"ID":"plan"},{"ID":"first","StagesFrom":"plan/a.json"},{"ID":"second","StagesFrom":"plan/b.json"}]`
	rs := state.RunState{Stages: map[string]state.StageState{
		"plan":   {Status: state.StatusDone},
		"first":  {Status: state.StatusDone},
		"second": {Status: state.StatusFailed},
	}}
	tests := []struct {
		name     string
		registry string
		want     []string
	}{
		{"only the point that does not stand", registry, []string{"first"}},
		{"a run of an earlier version has no registry", "", nil},
		{"a registry that cannot be read hides nothing", "{", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slices.Sorted(maps.Keys(stagestatus.HiddenPoints(savedRun(t, tt.registry), rs)))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("hidden points = %v, want %v", got, tt.want)
			}
		})
	}
}
