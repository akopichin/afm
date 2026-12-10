package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
)

// A loop the flow declares wrongly stops the pass before any stage starts, with the text the engine's Open gives,
// and the prompt (user text) stays out of it. A flow built in code skips the validation of flow.yaml.
func TestExecuteFlow_UnreadableLoopIntervalStopsBeforeTheRunStarts(t *testing.T) {
	const marker = "PROMPT-MARKER-5d1e"
	fx := newExitOnFailFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	f, err := flow.ParseFile(fx.flowPath)
	if err != nil {
		t.Fatal(err)
	}
	stageID := f.Stages[0].ID
	f.Stages[0].Assistants = flow.StageAssistants{{
		Profile: "watcher",
		Trigger: assistants.TriggerOnMessage,
		Loop:    &flow.StageAssistantLoop{Every: "soon", Prompt: marker},
	}}
	cfg := config.Default()
	port := 0
	cfg.Server.Port = &port

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var runErr error
	captureOutput(t, func() {
		_, runErr = executeFlow(ctx, f, cfg, nil, runOptions{runName: f.Name})
	})

	if runErr == nil {
		t.Fatal("executeFlow accepted a loop with an unreadable interval")
	}
	for _, want := range []string{`stage "` + stageID + `"`, `assistant "watcher"`, "loop.every"} {
		if !strings.Contains(runErr.Error(), want) {
			t.Errorf("error %q does not contain %q", runErr, want)
		}
	}
	if strings.Contains(runErr.Error(), marker) {
		t.Errorf("error %q leaks the prompt", runErr)
	}
	if dirs := fx.runDirs(); len(dirs) != 0 {
		t.Errorf("run directories = %v, want none: the pass must stop before the run is created", dirs)
	}
}
