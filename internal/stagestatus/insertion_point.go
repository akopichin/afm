package stagestatus

import (
	implgraph "github.com/akopichin/afm-engine/engine/inspection/graph"
	"github.com/akopichin/afm/contracts/state"
)

// HidesPoint reports whether the stage is an insertion point on its ordinary way: it only adds other stages, so it is
// no work to show or count. In any other status it is shown, because nothing else says why the run stands.
func HidesPoint(stagesFrom string, status state.StageStatus) bool {
	if stagesFrom == "" {
		return false
	}
	switch status {
	case state.StatusPending, state.StatusReady, state.StatusRunning, state.StatusDone:
		return true
	default:
		return false
	}
}

// HiddenPoints are the hidden stages of a saved run. Without a readable stage registry nothing is known to be an
// insertion point, so every stage is shown.
func HiddenPoints(runDir string, rs state.RunState) map[string]bool {
	stages, _, err := implgraph.LoadRegistry(runDir)
	if err != nil {
		return nil
	}
	hidden := map[string]bool{}
	for _, s := range stages {
		if HidesPoint(s.StagesFrom, rs.Stages[s.ID].Status) {
			hidden[s.ID] = true
		}
	}
	return hidden
}
