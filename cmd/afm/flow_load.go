package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// loadFlow is how afm reads a flow file: its stage packs expanded at their current versions, then flow.ParseFile.
// within is the pipeline snapshot a pipeline's flow takes its local packs from, "" for any other flow.
func loadFlow(ctx context.Context, path, within string) (*flow.Flow, stagepack.Resolved, error) {
	return continueFlow(ctx, path, within, "")
}

// continueFlow is loadFlow for a start that continues the run in runDir: the flow is expanded on the stage packs that
// run recorded, see stagepack.Continue. runDir "" starts a new run.
func continueFlow(ctx context.Context, path, within, runDir string) (*flow.Flow, stagepack.Resolved, error) {
	// Only a flow that uses a pack needs the cache; without a home directory it is refused there.
	cacheRoot, _ := pipelinesCacheRoot()
	opts := stagepack.Options{CacheRoot: cacheRoot, Within: within}
	var r stagepack.Resolved
	var err error
	if runDir == "" {
		r, err = stagepack.Resolve(ctx, path, opts)
	} else {
		r, err = stagepack.Continue(ctx, path, runDir, opts)
	}
	if err != nil {
		return nil, r, err
	}
	f, err := stagepack.Parse(r)
	return f, r, err
}

// reloadFlow reads the flow file again on the packs of start: no ref is resolved again, so one afm process keeps the
// pack versions it started with on every cycle and every check.
func reloadFlow(path string, start stagepack.Resolved) (*flow.Flow, stagepack.Resolved, error) {
	r, err := stagepack.ResolvePinned(path, start.Packs)
	if err != nil {
		return nil, r, err
	}
	f, err := stagepack.Parse(r)
	return f, r, err
}

// rereadFlowOfRun reads the flow file at path again for the run whose flow was read as run, see stagepack.ResolveAgain.
func rereadFlowOfRun(path string, run stagepack.Resolved) (*flow.Flow, error) {
	r, err := stagepack.ResolveAgain(path, nil, run)
	if err != nil {
		return nil, err
	}
	return stagepack.Parse(r)
}

// continuedRunDir is the engine's choice of run to continue, made before the flow is read, when that run recorded stage
// packs; "" otherwise. Only the newest run of a name is continued, so a run without a record costs no journal read.
func continuedRunDir(flowPath, worktreeName string) string {
	name := flowName(flowPath)
	if name == "" {
		return ""
	}
	runName := cmp.Or(worktreeName, name)
	latest := latestRunOf(runName)
	if _, err := os.Stat(filepath.Join(latest, stagepack.ProvenanceFile)); latest == "" || err != nil {
		return ""
	}
	runID, err := reopenedRunID(runName, &flow.Flow{Name: name})
	if err != nil || filepath.Join(runsDir(), runID) != latest || implstate.RunLockHeld(latest) {
		return ""
	}
	return latest
}

// latestRunOf is the newest run directory of runName, the one a start may continue; "" when there is none.
func latestRunOf(runName string) string {
	entries, _ := os.ReadDir(runsDir())
	var latest string
	for _, e := range entries {
		if e.IsDir() && implstate.RunIDBelongsTo(e.Name(), runName) && e.Name() > latest {
			latest = e.Name()
		}
	}
	if latest == "" {
		return ""
	}
	return filepath.Join(runsDir(), latest)
}

// flowName is the name a flow file declares, read without expanding or parsing the flow. A pipe is not read, so that
// the parser still gets its contents.
func flowName(path string) string {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := os.ReadFile(path)
	var head struct {
		Name string `yaml:"name"`
	}
	if err != nil || yaml.Unmarshal(data, &head) != nil {
		return ""
	}
	return head.Name
}

// announcePackChanges warns once per start, on the console and in the continued run's feed, which stage packs changed
// since the run started: the run keeps the recorded versions and the change applies to a new run.
func announcePackChanges(ctx context.Context, packs stagepack.Resolved) {
	runDir := packs.ContinuedRun()
	if runDir == "" || config.ReExecedIntoContainer() {
		return
	}
	cacheRoot, _ := pipelinesCacheRoot()
	changes := stagepack.Changes(ctx, packs, stagepack.Options{CacheRoot: cacheRoot})
	if len(changes) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "warning: stage packs changed since run %s started:\n", filepath.Base(runDir))
	for _, c := range changes {
		fmt.Fprintf(os.Stderr, "  stage %q: %s\n", c.StageID, c.Text)
		if err := appendRunNotice(runDir, c.StageID, noticeStagePackChanged, map[string]string{"message": c.Text}); err != nil {
			fmt.Fprintf(os.Stderr, "warning: the change of stage %q is not in the run's feed: %v\n", c.StageID, err)
		}
	}
}

// loadedPipeline is a pipeline snapshot with the stage packs its flow uses.
type loadedPipeline struct {
	pipeline.Loaded
	packs stagepack.Resolved
}

// loadPipelineSnapshot reads the pipeline snapshot at dir; its flow is read by continueFlow like any flow file, for
// the run in runDir it continues, or for a new run when runDir is "".
func loadPipelineSnapshot(ctx context.Context, dir, runDir string) (loadedPipeline, error) {
	var packs stagepack.Resolved
	loaded, err := pipeline.LoadSnapshot(dir, func(path string) (*flow.Flow, error) {
		f, r, err := continueFlow(ctx, path, dir, runDir)
		packs = r
		return f, err
	})
	return loadedPipeline{Loaded: loaded, packs: packs}, err
}

// reloadPipelineFlow reads the pipeline's flow again from its snapshot, on the packs it was loaded with.
func reloadPipelineFlow(p loadedPipeline) (*flow.Flow, stagepack.Resolved, error) {
	var packs stagepack.Resolved
	f, err := pipeline.LoadFlow(p.Snapshot, p.Manifest, func(path string) (*flow.Flow, error) {
		f, r, err := reloadFlow(path, p.packs)
		packs = r
		return f, err
	})
	return f, packs, err
}

// noticeStagePackChanged is the feed notice of a pack stage that a continued run keeps although it changed.
const noticeStagePackChanged = "stage_pack_changed"

// appendRunNotice adds a notice to the run's notices.jsonl, which the dashboard replays to every client that connects.
// It is written before the run opens: no client is connected yet and no engine writes beside it.
func appendRunNotice(runDir, stageID, eventType string, data any) error {
	line, err := json.Marshal(struct {
		Time    time.Time `json:"time"`
		Type    string    `json:"type"`
		StageID string    `json:"stage_id"`
		Data    any       `json:"data,omitempty"`
	}{time.Now(), eventType, stageID, data})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(runDir, "notices.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}
