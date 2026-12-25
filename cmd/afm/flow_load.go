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

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/worktree"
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
	r, err := stagepack.ResolvePinned(path, start)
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

// runChoice is the run a start is prepared for.
type runChoice struct {
	saved *engine.SavedRun // the run to continue; nil for a new one
	flow  *flow.Flow       // the flow as that run executes it: a continued run keeps the templates it started with
	// isFinal is set once templates or the packs of a continued run are involved: the flow, its hooks and the container
	// then fit this run alone, and the engine may open no other one.
	isFinal bool
}

// chooseRun is the run a start of f, read with packs, is prepared for, given the one the engine would resume (nil for
// none). Beside a run another afm holds the engine starts a new one.
func chooseRun(saved *engine.SavedRun, f *flow.Flow, packs stagepack.Resolved, held heldRuns) runChoice {
	own := f
	if saved != nil {
		own = saved.Flow(f)
	}
	switch {
	case len(f.Templates) == 0 && len(own.Templates) == 0 && packs.ContinuedRun() == "":
		// The engine takes any run it finds when it opens one: Docker is prepared for saved, even a held one, and for f.
		return runChoice{saved: saved, flow: f}
	case saved == nil || held.has(saved.RunID()):
		return runChoice{flow: f, isFinal: true}
	default:
		return runChoice{saved: saved, flow: own, isFinal: true}
	}
}

// heldRuns remembers for one preparation of a start which runs another afm holds: a run released meanwhile must not be
// passed over when the packs are read and continued when the run is chosen.
type heldRuns map[string]bool

func (h heldRuns) has(runID string) bool {
	held, isKnown := h[runID]
	if !isKnown {
		held = implstate.RunLockHeld(filepath.Join(runsDir(), runID))
		h[runID] = held
	}
	return held
}

// preparedRun is what the host tells the container of the run it has prepared it for.
type preparedRun struct {
	id              string // empty for a new run
	hasOwnTemplates bool   // the run had saved its templates by then
}

// asPrepared is c, chosen in the container for the flow f, turned into the run the host has prepared the container for.
func (c runChoice) asPrepared(host preparedRun, f *flow.Flow) (runChoice, error) {
	if host.id == "" {
		return runChoice{flow: f, isFinal: true}, nil
	}
	if c.saved.RunID() != host.id || c.saved.SavedTemplatesSince(host.hasOwnTemplates, f) {
		return c, errRunLost(host.id)
	}
	return c, nil
}

// checkReadFor refuses c when its flow was read with packs for another run: for readFor, or for a new one when readFor is
// empty. A run goes on with the stage packs it recorded and gets no pack template once it has templates of its own.
func (c runChoice) checkReadFor(readFor string, packs stagepack.Resolved) error {
	chosen := c.saved.RunID()
	if readFor != "" && readFor != chosen {
		return errRunLost(readFor)
	}
	if readFor != "" || chosen == "" || !c.isFinal {
		return nil
	}
	if recordedPacks(filepath.Join(runsDir(), chosen)) || c.saved.HasOwnTemplates() && packs.HasPackTemplates() {
		return fmt.Errorf("run %s was not there to continue when the flow was read: %w", chosen, engine.ErrRunChanged)
	}
	return nil
}

// recordedPacks tells whether the run in runDir began with stage packs.
func recordedPacks(runDir string) bool {
	_, err := os.Stat(filepath.Join(runDir, stagepack.ProvenanceFile))
	return err == nil
}

// errRunLost tells that the start was prepared to continue runID, which it can no longer do.
func errRunLost(runID string) error {
	return fmt.Errorf("continue run %s: %w", runID, engine.ErrRunChanged)
}

// continuedRun names the run a start under worktreeName continues (see stagepack.Options.Continue), given the flow's
// declared name, when the engine reopens the newest run of that run name and it recorded stage packs or, for stageIDs,
// has fixed its templates; only such a run costs a look at its journal.
func continuedRun(worktreeName string, held heldRuns) func(flowName string, stageIDs []string) string {
	return func(flowName string, stageIDs []string) string {
		runName := runNameFor(worktreeName, flowName)
		if runName == "" {
			return ""
		}
		latest := latestRunOf(runName)
		recorded := recordedPacks(latest)
		if latest == "" || !recorded && stageIDs == nil {
			return ""
		}
		f := &flow.Flow{Name: flowName}
		if recorded {
			stageIDs = []string{"unknown"} // a run stopped before its journal got a stage is reopened too
		}
		for _, id := range stageIDs {
			f.Stages = append(f.Stages, flow.Stage{ID: id})
		}
		saved, err := engine.SavedRunFor(worktree.ClearNone, runsDir(), runName, f)
		if err != nil || filepath.Join(runsDir(), saved.RunID()) != latest || held.has(saved.RunID()) {
			return ""
		}
		// The engine takes the flow as it is for a run that has not fixed its templates.
		if !recorded && !saved.HasOwnTemplates() {
			return ""
		}
		return latest
	}
}

// continueRunIn names runDir as the run a start continues, as a pipeline's binding does.
func continueRunIn(runDir string) func(string, []string) string {
	return func(string, []string) string { return runDir }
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
		fmt.Fprintf(os.Stderr, "  %s\n", c)
	}
}

// pinnedPacks pin the stage packs the newest earlier run of this pipeline commit recorded in its binding: a new run
// of the same commit takes the same Git commits of them, whatever their refs name now.
func pinnedPacks(src pipeline.Source, commit string) stagepack.Options {
	if commit == "" {
		return stagepack.Options{}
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
		return stagepack.Options{}
	}
	return bindingPacks(*newest)
}

// bindingPacks pin the stage packs and libraries b recorded, none when it recorded none or the record cannot be read.
func bindingPacks(b pipeline.Binding) stagepack.Options {
	return stagepack.Options{Pinned: recordsOf[stagepack.PackRecord](b.StagePacks), PinnedLibraries: recordsOf[stagepack.LibraryRecord](b.StageLibraries)}
}

func recordsOf[T any](data json.RawMessage) []T {
	var records []T
	if len(data) == 0 || json.Unmarshal(data, &records) != nil {
		return nil
	}
	return records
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
