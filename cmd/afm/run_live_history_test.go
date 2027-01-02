package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

type feedAction struct{ ID, Tool, Detail string }

// Агент ждёт файл go: вкладка успевает подключиться и получить действия живыми.
const liveHistoryAgent = `#!/bin/sh
cat > /dev/null
while [ ! -e "$FIXTURE_GO" ]; do sleep 0.05; done
long=$(printf 'x%.0s' $(seq 1 300))
printf '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"%s"}}]}}\n' "$long"
printf '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"WebSearch","input":{"query":"%s"}}]}}\n' "$long"
printf '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"%s"}}]}}\n' "$long"
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"%s"},{"type":"tool_use","name":"Bash","input":{"command":"%s"}}]}}\n' "$long" "$long"
echo '# ok' > "$AFM_STAGE_DIR/execution_summary.md"
`

func agentActions(events []struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}) []feedAction {
	var out []feedAction
	for _, e := range events {
		var d struct{ ID, Tool, Detail string }
		if e.Type == "agent_action" && json.Unmarshal(e.Data, &d) == nil {
			out = append(out, feedAction(d))
		}
	}
	return out
}

// Лента узнаёт копию действия по номеру: live и история обязаны отдавать номер и текст одинаково при любом пределе.
func TestLiveAndHistory_GiveTheSameAgentActions(t *testing.T) {
	for _, limit := range []int{0, 50} {
		t.Run(fmt.Sprintf("truncate_output=%d", limit), func(t *testing.T) {
			fx := newExitOnFailFixture(t)
			goFile := filepath.Join(fx.root, "go")
			t.Setenv("FIXTURE_GO", goFile)
			agent := fx.write("live-agent.sh", liveHistoryAgent)
			if err := os.Chmod(agent, 0o755); err != nil {
				t.Fatal(err)
			}
			fx.write("flow.yaml", fmt.Sprintf(`name: live-history
stages:
  - id: work
    agents: [auto]
    interactive: false
    auto_approve: true
    command: %s
`, agent))
			f, err := flow.ParseFile(fx.flowPath)
			if err != nil {
				t.Fatal(err)
			}
			port, err := pickFreeLoopbackPort()
			if err != nil {
				t.Fatal(err)
			}
			cfg := config.Config{Server: config.ServerConfig{Port: &port}}
			cfg.Executor.TruncateOutput = limit

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			captureOutput(t, func() {
				flowRun := startBackgroundFlow(ctx, f, cfg, runOptions{launch: launchCore, runName: f.Name})
				defer flowRun.stop(t, cancel)
				base := fmt.Sprintf("http://localhost:%d", port)
				waitFor(t, "the API to listen", func() bool {
					resp, err := http.Get(base + "/api/runtime")
					if err != nil {
						return false
					}
					_ = resp.Body.Close()
					return true
				})

				ws := dialWS(t, base)
				defer ws.Close()
				var live []feedAction
				liveDone := make(chan struct{})
				go func() {
					defer close(liveDone)
					for len(live) < 5 {
						_ = ws.SetReadDeadline(time.Now().Add(loopTestTimeout))
						var e struct {
							Type string          `json:"type"`
							Data json.RawMessage `json:"data"`
						}
						if ws.ReadJSON(&e) != nil {
							return
						}
						live = append(live, agentActions([]struct {
							Type string          `json:"type"`
							Data json.RawMessage `json:"data"`
						}{e})...)
					}
				}()
				if err := os.WriteFile(goFile, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				select {
				case <-liveDone:
				case <-time.After(loopTestTimeout):
					t.Fatal("timed out waiting for the live agent actions")
				}

				waitFor(t, "the run to finish", func() bool {
					dirs := fx.runDirs()
					return len(dirs) == 1 && runLevelEventSoFar(filepath.Join(fx.root, ".afm", "runs", dirs[0])) == "run_finished"
				})
				_, body := getBody(t, base+"/api/events")
				var history []struct {
					Type string          `json:"type"`
					Data json.RawMessage `json:"data"`
				}
				if err := json.Unmarshal([]byte(body), &history); err != nil {
					t.Fatal(err)
				}
				got := agentActions(history)
				if len(live) != 5 || live[0].ID == "" || live[0].ID == live[4].ID || !slices.Equal(got, live) {
					t.Errorf("history actions differ from live ones (limit %d)\nlive:    %v\nhistory: %v", limit, live, got)
				}
			})
		})
	}
}
