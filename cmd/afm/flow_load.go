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

// within is the pipeline snapshot the flow takes local packs from, "" for any other flow.
func loadFlow(ctx context.Context, path, within string) (*flow.Flow, stagepack.Resolved, error) {
	return readFlow(ctx, path, stagepack.Options{Within: within})
}

// opts name the run being continued and the pipeline's pinned Git commits.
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

// No ref is resolved again: one afm process keeps the pack versions it started with.
func reloadFlow(path string, start stagepack.Resolved) (*flow.Flow, stagepack.Resolved, error) {
	r, err := stagepack.ResolvePinned(path, start)
	if err != nil {
		return nil, r, err
	}
	f, err := stagepack.Parse(r)
	return f, r, err
}

func rereadFlowOfRun(path string, run stagepack.Resolved) (*flow.Flow, error) {
	r, err := stagepack.ResolveAgain(path, nil, run)
	if err != nil {
		return nil, err
	}
	return stagepack.Parse(r)
}

type runChoice struct {
	saved *engine.SavedRun // nil for a new run
	flow  *flow.Flow       // a continued run keeps the templates it started with
	// Templates or a continued run's packs: flow, hooks and container fit this run alone, the engine may open no other.
	isFinal bool
}

// saved is the run the engine would resume, nil for none; beside a run another afm holds it starts a new one.
func chooseRun(saved *engine.SavedRun, f *flow.Flow, packs stagepack.Resolved, held heldRuns) runChoice {
	own := f
	if saved != nil {
		own = saved.Flow(f)
	}
	switch {
	case len(f.Templates) == 0 && len(own.Templates) == 0 && packs.ContinuedRun() == "":
		// The engine takes any run it finds, so Docker is prepared for saved even if it is held.
		return runChoice{saved: saved, flow: f}
	case saved == nil || held.has(saved.RunID()):
		return runChoice{flow: f, isFinal: true}
	default:
		return runChoice{saved: saved, flow: own, isFinal: true}
	}
}

// One preparation asks once: a run released meanwhile must not be continued after the packs skipped it.
type heldRuns map[string]bool

func (h heldRuns) has(runID string) bool {
	held, isKnown := h[runID]
	if !isKnown {
		held = implstate.RunLockHeld(filepath.Join(runsDir(), runID))
		h[runID] = held
	}
	return held
}

// What the host tells the container about the run it prepared it for.
type preparedRun struct {
	id              string // empty for a new run
	hasOwnTemplates bool   // the run had saved its templates by then
}

func (c runChoice) asPrepared(host preparedRun, f *flow.Flow) (runChoice, error) {
	if host.id == "" {
		return runChoice{flow: f, isFinal: true}, nil
	}
	if c.saved.RunID() != host.id || c.saved.SavedTemplatesSince(host.hasOwnTemplates, f) {
		return c, errRunLost(host.id)
	}
	return c, nil
}

// readFor "" means a new run: a run keeps its recorded packs and gets no pack template once it has its own.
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

func recordedPacks(runDir string) bool {
	_, err := os.Stat(filepath.Join(runDir, stagepack.ProvenanceFile))
	return err == nil
}

func errRunLost(runID string) error {
	return fmt.Errorf("continue run %s: %w", runID, engine.ErrRunChanged)
}

// The engine reopens the newest run of the name; only one with packs or fixed templates costs a journal read.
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
		// Without fixed templates the engine takes the flow as it is.
		if !recorded && !saved.HasOwnTemplates() {
			return ""
		}
		return latest
	}
}

func continueRunIn(runDir string) func(string, []string) string {
	return func(string, []string) string { return runDir }
}

// "" when there is none.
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

// Adds the command that continues the run once the missing pack snapshot is back.
func withRerunCommand(err error, cmd *cobra.Command, args []string) error {
	if !errors.Is(err, stagepack.ErrSnapshotMissing) {
		return err
	}
	words := commandWords(cmd)
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			words = append(words, "--")
		}
		words = append(words, shellQuote(arg))
	}
	return fmt.Errorf("%w\n  then continue the run with: %s", err, strings.Join(words, " "))
}

// For a local pipeline this compares the directory the user edits, not the snapshot the run reads.
func packChangesOf(ctx context.Context, packs stagepack.Resolved, plan *pipelinePlan) []stagepack.Change {
	var sourceDir string
	if plan != nil && plan.resume != nil && plan.resume.Source.Kind == pipeline.SourceLocal {
		sourceDir = plan.resume.Source.Location
	}
	cacheRoot, _ := pipelinesCacheRoot()
	return stagepack.Changes(ctx, packs, cacheRoot, sourceDir)
}

// The run's feed gets the same notices.
func warnPackChanges(runID string, changes []stagepack.Change) {
	if len(changes) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "warning: stage packs changed since run %s started:\n", runID)
	for _, c := range changes {
		fmt.Fprintf(os.Stderr, "  %s\n", c)
	}
}

// A new run of the same pipeline commit takes the same pack commits, whatever their refs name now.
func pinnedPacks(src pipeline.Source, commit string) stagepack.Options {
	if commit == "" {
		return stagepack.Options{}
	}
	// The search for a run to continue already reported an unreadable binding.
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

// None when b recorded none or the record cannot be read.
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

type loadedPipeline struct {
	pipeline.Loaded
	packs stagepack.Resolved
}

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

func reloadPipelineFlow(p loadedPipeline) (*flow.Flow, stagepack.Resolved, error) {
	var packs stagepack.Resolved
	f, err := pipeline.LoadFlow(p.Snapshot, p.Manifest, func(path string) (*flow.Flow, error) {
		f, r, err := reloadFlow(path, p.packs)
		packs = r
		return f, err
	})
	return f, packs, err
}
