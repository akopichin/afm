package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/pipeline"
	"github.com/akopichin/afm/pkg/stagepack"
)

// loadFlow is how afm reads a flow file: its stage packs expanded at their current versions, then flow.ParseFile.
// within is the pipeline snapshot a pipeline's flow takes its local packs from, "" for any other flow.
func loadFlow(ctx context.Context, path, within string) (*flow.Flow, stagepack.Resolved, error) {
	return readFlow(ctx, path, stagepack.Options{Within: within})
}

// readFlow is loadFlow for a start: opts name the run it continues (see continuedRun) and the Git commits a pipeline
// already pinned; the packs come from afm's cache.
func readFlow(ctx context.Context, path string, opts stagepack.Options) (*flow.Flow, stagepack.Resolved, error) {
	// Only a flow that uses a pack needs the cache; without a home directory it is refused there.
	opts.CacheRoot, _ = pipelinesCacheRoot()
	r, err := stagepack.Resolve(ctx, path, opts)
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

// continuedRun names the run a start under worktreeName continues, given the flow's declared name, when the engine
// reopens the newest run of that run name and it recorded stage packs; only such a run costs a look at its journal.
func continuedRun(worktreeName string) func(flowName string) string {
	return func(flowName string) string {
		runName := runNameFor(worktreeName, flowName)
		if runName == "" {
			return ""
		}
		latest := latestRunOf(runName)
		if _, err := os.Stat(filepath.Join(latest, stagepack.ProvenanceFile)); latest == "" || err != nil {
			return ""
		}
		// One stage is declared: a run stopped before its journal got a stage is reopened too.
		runID, err := reopenedRunID(runName, &flow.Flow{Name: flowName, Stages: []flow.Stage{{ID: "unknown"}}})
		if err != nil || filepath.Join(runsDir(), runID) != latest || implstate.RunLockHeld(latest) {
			return ""
		}
		return latest
	}
}

// continueRunIn names runDir as the run a start continues, as a pipeline's binding does.
func continueRunIn(runDir string) func(string) string {
	return func(string) string { return runDir }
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

// withRerunCommand adds to an error about a missing stage pack snapshot the command that continues the run once the
// snapshot is back: this afm run command, with the afm root, the flags given and the flow.
func withRerunCommand(err error, cmd *cobra.Command, args []string) error {
	if !errors.Is(err, stagepack.ErrSnapshotMissing) {
		return err
	}
	words := commandWords(cmd)
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			words = append(words, "--") // a flow path may start with a dash
		}
		words = append(words, shellQuote(arg))
	}
	return fmt.Errorf("%w\n  then continue the run with: %s", err, strings.Join(words, " "))
}

// packChangesOf lists what changed in the stage packs of the run this start continues. For a pipeline from a local
// directory that is the directory the user edits, not the snapshot the run reads.
func packChangesOf(ctx context.Context, packs stagepack.Resolved, plan *pipelinePlan) []stagepack.Change {
	var sourceDir string
	if plan != nil && plan.resume != nil && plan.resume.Source.Kind == pipeline.SourceLocal {
		sourceDir = plan.resume.Source.Location
	}
	cacheRoot, _ := pipelinesCacheRoot()
	return stagepack.Changes(ctx, packs, cacheRoot, sourceDir)
}

// warnPackChanges tells on the console what changed in the stage packs of the continued run runID; the run's feed
// gets the same notices.
func warnPackChanges(runID string, changes []stagepack.Change) {
	if len(changes) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "warning: stage packs changed since run %s started:\n", runID)
	for _, c := range changes {
		fmt.Fprintf(os.Stderr, "  stage %q: %s\n", c.StageID, c.Text)
	}
}

// pinnedPacks are the stage packs the newest earlier run of this pipeline commit recorded in its binding: a new run
// of the same commit takes the same Git commits of them, whatever their refs name now.
func pinnedPacks(src pipeline.Source, commit string) []stagepack.PackRecord {
	if commit == "" {
		return nil
	}
	// An unreadable binding was already reported by the search for a run to continue.
	bindings, _ := pipeline.ReadBindings(pipeline.BindingsDir(absRootDir()))
	var newest *pipeline.Binding
	for i, b := range bindings {
		if b.Source.Identity() == src.Identity() && b.Commit == commit && len(b.StagePacks) > 0 && (newest == nil || b.CreatedAt.After(newest.CreatedAt)) {
			newest = &bindings[i]
		}
	}
	if newest == nil {
		return nil
	}
	return bindingPacks(*newest)
}

// bindingPacks are the stage packs b recorded, none when it recorded none or the record cannot be read.
func bindingPacks(b pipeline.Binding) []stagepack.PackRecord {
	var packs []stagepack.PackRecord
	if len(b.StagePacks) == 0 || json.Unmarshal(b.StagePacks, &packs) != nil {
		return nil
	}
	return packs
}

// loadedPipeline is a pipeline snapshot with the stage packs its flow uses.
type loadedPipeline struct {
	pipeline.Loaded
	packs stagepack.Resolved
}

// loadPipelineSnapshot reads the pipeline snapshot at dir; its flow is read by readFlow like any flow file, with the
// stage pack options of this start.
func loadPipelineSnapshot(ctx context.Context, dir string, opts stagepack.Options) (loadedPipeline, error) {
	opts.Within = dir
	var packs stagepack.Resolved
	loaded, err := pipeline.LoadSnapshot(dir, func(path string) (*flow.Flow, error) {
		f, r, err := readFlow(ctx, path, opts)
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
