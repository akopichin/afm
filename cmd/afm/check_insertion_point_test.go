package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
)

func TestCheck_ShowsAnInsertionPointOnlyWhenItStands(t *testing.T) {
	for end, want := range map[state.StageStatus]bool{state.StatusDone: false, state.StatusFailed: true} {
		t.Run(string(end), func(t *testing.T) {
			chdirTemp(t)
			runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
			writeEventsLog(t, runDir, []state.Transition{
				{Seq: 1, Time: time.Now(), StageID: "plan", From: state.StatusPending, To: state.StatusDone, Event: "test"},
				{Seq: 2, Time: time.Now(), StageID: "tasks", From: state.StatusPending, To: end, Event: "test"},
			})
			registry, err := json.Marshal([]flow.Stage{{ID: "plan"}, {ID: "tasks", StagesFrom: "plan/stages.json"}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(runDir, "graph_registry.json"), registry, 0o600); err != nil {
				t.Fatal(err)
			}

			out := captureStdout(t, func() {
				if err := newCheckCmd().Execute(); err != nil {
					t.Fatal(err)
				}
			})

			if !strings.Contains(out, "plan ") {
				t.Errorf("the ordinary stage is missing:\n%s", out)
			}
			if strings.Contains(out, "tasks ") != want {
				t.Errorf("a point in %s: shown = %v, want %v:\n%s", end, !want, want, out)
			}
		})
	}
}
