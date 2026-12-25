package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
)

// pointBudgets declares the scopes a budget pause of the run leaves in the journal.
const pointBudgets = `{"seq":3,"kind":"operation_committed","schema_version":1,"operation_id":"declare","actor":{},"target":{},` +
	`"payload":{"op_kind":"budget_declare","effects":[` +
	`{"kind":"budget_scope_declared","target":{},"payload":{"scope":"run","kind":"run","base":{"tokens":1000,"stop_policy":"hard"},"base_source":"declaration","declaration":{"kind":"flow"}}},` +
	`{"kind":"budget_scope_declared","target":{},"payload":{"scope":"stage:tasks","kind":"stage","parent":"run","base_source":"none"}}]}}`

// The table and the budgets follow the same rule.
func TestCheck_ShowsAnInsertionPointOnlyWhenItStands(t *testing.T) {
	for end, want := range map[state.StageStatus]bool{state.StatusDone: false, state.StatusFailed: true} {
		t.Run(string(end), func(t *testing.T) {
			chdirTemp(t)
			runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
			writeEventsLog(t, runDir, []state.Transition{
				{Seq: 1, Time: time.Now(), StageID: "plan", From: state.StatusPending, To: state.StatusDone, Event: "test"},
				{Seq: 2, Time: time.Now(), StageID: "tasks", From: state.StatusPending, To: end, Event: "test"},
			})
			events, err := os.OpenFile(filepath.Join(runDir, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = events.WriteString(pointBudgets + "\n")
			if err := errors.Join(err, events.Close()); err != nil {
				t.Fatal(err)
			}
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
			table, budgets, ok := strings.Cut(out, budgetsTitle)
			if !ok || !strings.Contains(budgets, "Run ") {
				t.Fatalf("the budgets of the run are missing:\n%s", out)
			}
			if strings.Contains(table, "tasks ") != want || strings.Contains(budgets, "Stage tasks") != want {
				t.Errorf("a point in %s: want it shown in the table and the budgets = %v:\n%s", end, want, out)
			}
		})
	}
}
