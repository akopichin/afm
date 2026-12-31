package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/contracts/worktree"
	"github.com/akopichin/afm/pkg/pipeline"
)

type pipelinePlan struct {
	setup    pipelineSetup
	resume   *pipeline.Binding // nil starts a new run
	runName  string
	worktree string
	forceNew bool
	notices  []string // printed with the banner
	others   []string // unfinished runs of this pipeline the plan did not pick
}

func (p *pipelinePlan) mode() string {
	if p.resume != nil {
		return "continuing run " + p.resume.RunID
	}
	return "new run"
}

type planInput struct {
	source   pipeline.Source
	options  *pipelineOptions
	base     config.Config
	worktree string // the --worktree value
	clear    worktree.ClearMode
	forceNew bool // a task starts a new run without discarding the worktree
}

// No clear flag and no task.
func (in planInput) continuesRun() bool { return in.clear == worktree.ClearNone && !in.forceNew }

// Continues only a binding matching source and --worktree that the engine would reopen.
// An unfinished run of that name that this pipeline does not own stops the start.
func planPipelineRun(ctx context.Context, in planInput) (*pipelinePlan, error) {
	if in.continuesRun() {
		choice, err := findResumable(ctx, in)
		if err != nil {
			return nil, err
		}
		if choice != nil {
			return resumePlan(ctx, in, choice)
		}
	}
	loaded, commit, err := loadFreshPipeline(ctx, in.source)
	if err != nil {
		return nil, err
	}
	runName := runNameFor(in.worktree, loaded.Flow.Name)
	if in.continuesRun() {
		if err := refuseForeignUnfinishedRun(runName, loaded.Flow); err != nil {
			return nil, err
		}
	}
	setup, err := assemblePipeline(in.base, loaded, in.source, commit, in.options)
	if err != nil {
		return nil, err
	}
	return &pipelinePlan{setup: setup, runName: runName, worktree: in.worktree, forceNew: true}, nil
}

// The engine would run the new package's flow over that progress.
func refuseForeignUnfinishedRun(runName string, f *flow.Flow) error {
	saved, err := engine.SavedRunFor(worktree.ClearNone, runsDir(), runName, f)
	if err != nil {
		return err
	}
	if saved == nil {
		return nil
	}
	return fmt.Errorf("an unfinished run %q exists in %s that was not started from this pipeline source with this --worktree; "+
		"continue it with the same --pipeline and --worktree, start separately with --worktree <new name>, or discard it with --worktree-clear", runName, runsDir())
}

type resumeChoice struct {
	binding pipeline.Binding
	loaded  loadedPipeline
	others  []string
}

// The engine names the run it reopens; an unreadable snapshot stops the start only for that run.
func findResumable(ctx context.Context, in planInput) (*resumeChoice, error) {
	bindings, readErr := pipeline.ReadBindings(pipeline.BindingsDir(absRootDir()))
	if readErr != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", readErr)
	}
	var matches []resumeChoice
	reopened := map[string]string{} // run name -> the run the engine reopens, empty for none
	var unreadable []unreadableBinding
	for _, b := range pipeline.FindBindings(bindings, in.source.Identity(), in.worktree) {
		loaded, err := loadBoundSnapshot(ctx, b)
		if err != nil {
			// Finished and gone runs need no snapshot.
			if done, _ := isSuccessfulRun(runsDir(), b.RunID); done || !runExists(b.RunID) {
				continue
			}
			unreadable = append(unreadable, unreadableBinding{binding: b, err: err})
			continue
		}
		expected := runNameFor(in.worktree, loaded.Flow.Name)
		if b.RunName != expected {
			continue
		}
		runID, err := reopenedRunID(expected, loaded.Flow)
		if err != nil {
			return nil, err
		}
		reopened[expected] = runID
		if runID == b.RunID {
			matches = append(matches, resumeChoice{binding: b, loaded: loaded})
		}
	}
	for _, u := range unreadable {
		stops, err := snapshotStopsStart(u.binding, reopened)
		if err != nil {
			return nil, err
		}
		if stops {
			return nil, fmt.Errorf("run %s of pipeline %s cannot be continued: %w", u.binding.RunID, u.binding.Package.Name, u.err)
		}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	chosen := matches[0] // FindBindings is newest first
	for _, other := range matches[1:] {
		chosen.others = append(chosen.others, other.binding.RunID)
	}
	return &chosen, nil
}

// One stage is declared, as the package's are unknown: a run with an empty journal still counts.
func snapshotStopsStart(b pipeline.Binding, reopened map[string]string) (bool, error) {
	runID, asked := reopened[b.RunName]
	if !asked {
		var err error
		if runID, err = reopenedRunID(b.RunName, &flow.Flow{Name: b.RunName, Stages: []flow.Stage{{ID: "unknown"}}}); err != nil {
			return false, err
		}
		reopened[b.RunName] = runID
	}
	return runID == b.RunID, nil
}

// Empty when it starts a new one.
func reopenedRunID(runName string, f *flow.Flow) (string, error) {
	saved, err := engine.SavedRunFor(worktree.ClearNone, runsDir(), runName, f)
	if err != nil {
		return "", err
	}
	return saved.RunID(), nil
}

type unreadableBinding struct {
	binding pipeline.Binding
	err     error
}

func runExists(runID string) bool {
	_, err := os.Stat(filepath.Join(runsDir(), runID))
	return err == nil
}

// A missing Git snapshot is rebuilt from the cached commit; a local one cannot be, its source may have changed.
func loadBoundSnapshot(ctx context.Context, b pipeline.Binding) (loadedPipeline, error) {
	packs := bindingPacks(b)
	packs.Continue = continueRunIn(filepath.Join(runsDir(), b.RunID))
	loaded, err := loadPipelineSnapshot(ctx, b.SnapshotDir, packs)
	if err == nil {
		if loaded.Snapshot.SHA256 != b.ContentSHA256 {
			return loadedPipeline{}, fmt.Errorf("snapshot %s has content %s, recorded %s", b.SnapshotDir, loaded.Snapshot.SHA256, b.ContentSHA256)
		}
		return loaded, nil
	}
	if b.Source.Kind != pipeline.SourceGit || b.Commit == "" || !errors.Is(err, os.ErrNotExist) {
		return loadedPipeline{}, err
	}
	cacheRoot, rootErr := pipelinesCacheRoot()
	if rootErr != nil {
		return loadedPipeline{}, rootErr
	}
	fetched, fetchErr := fetchPipeline(ctx, b.Source, cacheRoot, b.Commit)
	if fetchErr != nil {
		return loadedPipeline{}, fmt.Errorf("restore snapshot from commit %s: %w", b.Commit, fetchErr)
	}
	if fetched.Snapshot.SHA256 != b.ContentSHA256 {
		return loadedPipeline{}, fmt.Errorf("commit %s now yields content %s, recorded %s", b.Commit, fetched.Snapshot.SHA256, b.ContentSHA256)
	}
	return loadPipelineSnapshot(ctx, fetched.Snapshot.Dir, packs)
}

// The recorded snapshot with the options of this command.
func resumePlan(ctx context.Context, in planInput, choice *resumeChoice) (*pipelinePlan, error) {
	b := choice.binding
	setup, err := assemblePipeline(in.base, choice.loaded, b.Source, b.Commit, in.options)
	if err != nil {
		return nil, err
	}
	runDir := filepath.Join(runsDir(), b.RunID)
	if err := ensureRunUnlocked(runDir); err != nil {
		return nil, err
	}
	notices := resumeNotices(ctx, in, b, setup, runDir)
	return &pipelinePlan{setup: setup, resume: &b, runName: b.RunName, worktree: in.worktree, notices: notices, others: choice.others}, nil
}

// The engine would silently start a different run than the plan predicted.
func ensureRunUnlocked(runDir string) error {
	if implstate.RunLockHeld(runDir) {
		return fmt.Errorf("run %s is held by another afm process; stop it or wait before continuing", filepath.Base(runDir))
	}
	return nil
}

func resumeNotices(ctx context.Context, in planInput, b pipeline.Binding, setup pipelineSetup, runDir string) []string {
	var notices []string
	if in.source.Ref != "" && in.source.Ref != b.Source.Ref {
		notices = append(notices, fmt.Sprintf("the requested ref %q is not applied to a continued run; it stays on commit %s", in.source.Ref, b.Commit))
	}
	if b.Source.Kind == pipeline.SourceLocal {
		if n := localSourceChange(ctx, b); n != "" {
			notices = append(notices, n)
		}
	}
	notices = append(notices, optionsNotices(b.Options, setup.options)...)
	notices = append(notices, interactiveSwitchNotices(b, setup, runDir)...)
	return notices
}

// Best effort: the run continues on its snapshot regardless.
func localSourceChange(ctx context.Context, b pipeline.Binding) string {
	cacheRoot, err := pipelinesCacheRoot()
	if err != nil {
		return ""
	}
	fetched, err := fetchPipeline(ctx, b.Source, cacheRoot, "")
	if err != nil || fetched.Snapshot.SHA256 == b.ContentSHA256 {
		return ""
	}
	return fmt.Sprintf("the package source %s changed since the run started (content sha256:%.12s, now sha256:%.12s); continuing on the recorded snapshot",
		b.Source.Location, b.ContentSHA256, fetched.Snapshot.SHA256)
}

// The same file with new contents is the normal case and stays quiet. Options are never reapplied silently.
func optionsNotices(recorded *pipeline.OptionsRef, current *pipelineOptions) []string {
	switch {
	case recorded == nil:
		return nil
	case current == nil:
		return []string{fmt.Sprintf("this run was started with options %s; none are given now, so the package settings apply", recorded.Path)}
	case current.ref.Path != recorded.Path:
		return []string{fmt.Sprintf("this run was started with options %s; now using %s", recorded.Path, current.ref.Path)}
	}
	return nil
}

// The new client cannot continue the old client's saved session.
func interactiveSwitchNotices(b pipeline.Binding, setup pipelineSetup, runDir string) []string {
	current, err := recipeRecords(setup.loaded.Flow, setup.cfg)
	if err != nil {
		return nil
	}
	rs, err := implstate.LoadRunState(runDir)
	if err != nil {
		return nil
	}
	stages := slices.Clip(setup.loaded.Flow.Stages)
	for _, added := range rs.DynamicStages {
		if added.Stage.Template != "" { // its command is the package's, like a flow stage's
			stages = append(stages, added.Stage)
		}
	}
	var notices []string
	for _, stage := range stages {
		if !stage.Interactive || rs.Stages[stage.ID].Status == state.StatusDone {
			continue
		}
		was, hadRecord := b.Recipes[stage.Command]
		now := current[stage.Command]
		if stage.Command == "" || !hadRecord || was.Type == now.Type {
			continue
		}
		notices = append(notices, fmt.Sprintf("interactive stage %q: command %s changed client from %s to %s; its saved conversation does not carry over, the new client starts without it",
			stage.ID, stage.Command, was.Type, now.Type))
	}
	return notices
}

func (p *pipelinePlan) printNotices(w io.Writer) {
	for _, n := range p.notices {
		_, _ = fmt.Fprintf(w, "afm: notice: %s\n", n)
	}
	if len(p.others) > 0 {
		_, _ = fmt.Fprintf(w, "afm: other unfinished runs of this pipeline: %s\n", strings.Join(p.others, ", "))
	}
}
