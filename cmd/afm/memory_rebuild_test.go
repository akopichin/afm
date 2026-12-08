package main

import (
	implmemorypipeline "github.com/akopichin/afm-engine/testkit/memorypipeline"
	"github.com/akopichin/afm/contracts/state"

	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/internal/testenv"
)

func TestMemoryRebuildCmd_Registered(t *testing.T) {
	c, _, err := newRootCmd().Find([]string{"memory", "rebuild"})
	if err != nil || c.Name() != "rebuild" {
		t.Fatalf("got %v %v", c, err)
	}
}

func TestMemoryRebuildCmd_CommitFlagsMutuallyExclusive(t *testing.T) {
	root := newRootCmd()
	root.SetArgs([]string{"memory", "rebuild", "flow.yaml", "--commit", "--no-commit"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "exclusive") {
		t.Fatalf("want mutual-exclusion error, got %v", err)
	}
}

func TestParseCommitFlags_NoCommitFalseDoesNotForceNoCommit(t *testing.T) {
	cmd := newMemoryRebuildCmd()
	if err := cmd.Flags().Parse([]string{"--no-commit=false"}); err != nil {
		t.Fatal(err)
	}
	commitSet, commit, err := parseCommitFlags(cmd)
	if err != nil {
		t.Fatalf("parseCommitFlags: %v", err)
	}
	if commitSet {
		t.Error("commitSet = true, want false (--no-commit=false must be a no-op)")
	}
	if commit {
		t.Error("commit = true, want false")
	}
}

// TestParseCommitFlags_NoCommitTrueForcesNoCommit is the positive control:
// a bare --no-commit (value true) still forces no-commit as before.
func TestParseCommitFlags_NoCommitTrueForcesNoCommit(t *testing.T) {
	cmd := newMemoryRebuildCmd()
	if err := cmd.Flags().Parse([]string{"--no-commit"}); err != nil {
		t.Fatal(err)
	}
	commitSet, commit, err := parseCommitFlags(cmd)
	if err != nil {
		t.Fatalf("parseCommitFlags: %v", err)
	}
	if !commitSet {
		t.Error("commitSet = false, want true")
	}
	if commit {
		t.Error("commit = true, want false (no-commit forced)")
	}
}

func TestParseCommitFlags_MutualExclusionStillFires(t *testing.T) {
	cmd := newMemoryRebuildCmd()
	if err := cmd.Flags().Parse([]string{"--commit", "--no-commit"}); err != nil {
		t.Fatal(err)
	}
	_, _, err := parseCommitFlags(cmd)
	if err == nil || !strings.Contains(err.Error(), "exclusive") {
		t.Fatalf("want mutual-exclusion error, got %v", err)
	}
}

func TestMemoryRebuildCmd_HasWorktreeFlag(t *testing.T) {
	f := newMemoryRebuildCmd().Flags().Lookup("worktree")
	if f == nil {
		t.Fatal("newMemoryRebuildCmd: expected a --worktree flag")
	}
	if f.DefValue != "" {
		t.Errorf("--worktree default = %q, want empty", f.DefValue)
	}
}

func TestResolveExplicitRunDir(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "flow-20260101-000000-aaaa"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveExplicitRunDir(base, "flow", "flow-20260101-000000-aaaa"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"../escape", "sub/flow-x", `flow-2026\escape`, "flow\\x", ".", "..", "/abs",
		"other-20260101-000000-aaaa", "flow-20260101-000000-zzzz",
	} {
		if _, err := resolveExplicitRunDir(base, "flow", bad); err == nil {
			t.Errorf("want error for %q", bad)
		}
	}
}

func TestResolveExplicitRunDir_RejectsSymlink(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "flow-20260101-000000-aaaa")); err != nil {
		t.Skip("symlink unsupported")
	}
	if _, err := resolveExplicitRunDir(base, "flow", "flow-20260101-000000-aaaa"); err == nil {
		t.Fatal("symlinked run id must be rejected")
	}
}

// --- rebuildHandler integration test helpers -------------------------------

// nonEmptyDatasetYAML — валидный reflect_dataset.yaml (та же форма, что и
// pkg/memorypipeline's аналог), используется fakeMemoryRunner для KindReflect.
const nonEmptyDatasetYAML = `project_level:
  - prompt: "p1"
    chosen: "c1"
    rejected: "r1"
    source: log
session_level: []
`

// fakeMemoryRunner подменяет reflect/aggregate/prioritize/update без реальных агентов.
func fakeMemoryRunner() implmemorypipeline.AgentRunner {
	return func(_ context.Context, spec implmemorypipeline.AgentSpec) error {
		switch spec.Kind {
		case implmemorypipeline.KindReflect:
			return os.WriteFile(spec.DatasetOut, []byte(nonEmptyDatasetYAML), 0644)
		case implmemorypipeline.KindAggregate:
			return os.WriteFile(spec.Out, []byte("1. Pattern — a description\n"), 0644)
		case implmemorypipeline.KindPrioritize:
			return os.WriteFile(spec.Out, []byte("## High\n\n1. Pattern — a description\n\n## Medium\n\n## Low\n"), 0644)
		case implmemorypipeline.KindUpdate:
			return os.WriteFile(spec.TargetFile, []byte("# Project rules\n\n## Pattern\n\nA description.\n"), 0644)
		default:
			return errors.New("fakeMemoryRunner: unexpected kind " + spec.Kind)
		}
	}
}

// isolateHome prevents the developer's global Docker config from affecting rebuild tests.
func isolateHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

// withFakeMemoryPipeline overrides newRebuildPipeline for the duration of the test so rebuildHandler never
// spawns a real agent process; restores the original seam on cleanup.
func withFakeMemoryPipeline(t *testing.T) {
	t.Helper()
	prev := newRebuildPipeline
	t.Cleanup(func() { newRebuildPipeline = prev })
	newRebuildPipeline = func(p implmemorypipeline.Prompts, a implmemorypipeline.AgentConfig) *implmemorypipeline.Pipeline {
		return implmemorypipeline.New(p, a, implmemorypipeline.WithRunner(fakeMemoryRunner()))
	}
}

// writeFlowFile writes yaml content to a flow file under dir and returns its
// absolute path.
func writeFlowFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

// mkRunCLI creates a run directory under base with real FSM transitions for each given stage id, mirroring
// pkg/state's own mkRun test helper.
func mkRunCLI(t *testing.T, base, name string, statuses map[string]state.StageStatus) string {
	t.Helper()
	runDir := filepath.Join(base, name)
	ids := make([]string, 0, len(statuses))
	for id := range statuses {
		ids = append(ids, id)
	}
	store, err := implstate.Open(runDir, ids)
	if err != nil {
		t.Fatalf("mkRunCLI: Open: %v", err)
	}
	for id, status := range statuses {
		if status == state.StatusPending {
			continue
		}
		tr := state.Transition{StageID: id, From: state.StatusPending, To: status, Event: "test_setup"}
		if err := store.Apply(&tr); err != nil {
			t.Fatalf("mkRunCLI: Apply(%s -> %s): %v", id, status, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("mkRunCLI: Close: %v", err)
	}
	return runDir
}

// writeStageSession creates <runDir>/<stageID>/execution_summary.md — the minimal artifact
// SourceInventory.HasAgentSession recognizes as a real agent session.
func writeStageSession(t *testing.T, runDir, stageID string) {
	t.Helper()
	dir := filepath.Join(runDir, stageID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "execution_summary.md"), []byte("## Summary\ndone\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

const singleStageFlowYAML = `name: testflow
memory:
  path: memory
stages:
  - id: s1
    name: Build
    agents: [auto]
    reflect:
      file: s1.md
      mode: rw
`

// --- Step 1: preflight gates, before any pipeline/agent is touched ---------

func TestRebuildHandler_MissingMemoryConfig(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", `name: testflow
stages:
  - id: s1
    name: Build
    agents: [auto]
`)
	err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath})
	if err == nil || !strings.Contains(err.Error(), "no memory.path") {
		t.Fatalf("want 'no memory.path' error, got %v", err)
	}
}

func TestRebuildHandler_NoWritableTarget(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	// memory.mode:w set, but no stage declares reflect at all — review #12:
	// a bare mode:w is not "writable" without an actual write-reflect stage.
	flowPath := writeFlowFile(t, dir, "flow.yaml", `name: testflow
memory:
  path: memory
  mode: w
stages:
  - id: s1
    name: Build
    agents: [auto]
`)
	err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath})
	if err == nil || !strings.Contains(err.Error(), "no writable memory target") {
		t.Fatalf("want 'no writable memory target' error, got %v", err)
	}
}

// --- stage-set mismatch (independent of AllDone, review #1) ----------------

func TestCheckStageSetMatchesExact_SortedMissingAndExtra(t *testing.T) {
	rs := state.RunState{Stages: map[string]state.StageState{
		"b": {Status: state.StatusDone},
		"z": {Status: state.StatusDone},
		"a": {Status: state.StatusDone},
	}}
	err := checkStageSetMatchesExact(rs, []string{"a", "b", "c", "d"})
	if err == nil {
		t.Fatal("expected mismatch error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "missing [c d]") || !strings.Contains(msg, "extra [z]") {
		t.Fatalf("expected sorted missing/extra lists, got: %s", msg)
	}
}

func TestRebuildHandler_StageSetMismatch(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	// current flow declares TWO stages; the historical run only ever ran s1 — checkStageSetMatchesExact must
	// catch this even though resolveExplicitRunDir does not filter by topology.
	flowPath := writeFlowFile(t, dir, "flow.yaml", `name: testflow
memory:
  path: memory
stages:
  - id: s1
    name: Build
    agents: [auto]
    reflect:
      file: s1.md
      mode: rw
  - id: s2
    name: Test
    agents: [auto]
`)
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	err := rebuildHandler(context.Background(), rebuildOptions{
		FlowArg: flowPath, RunID: "testflow-20260101-000000-aaaa",
	})
	if err == nil {
		t.Fatal("expected stage-set mismatch error")
	}
	if !strings.Contains(err.Error(), "missing [s2]") {
		t.Fatalf("expected sorted missing list, got: %v", err)
	}
}

// --- no completed run: the error names what was searched ---

func TestRebuildHandler_NoRunNamesTheFlowOrWorktree(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)

	err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath})
	if err == nil || !strings.Contains(err.Error(), `flow "testflow"`) {
		t.Fatalf("the error must name the flow, got: %v", err)
	}
}

// --- explicit --run on an incomplete run (AllDone check) --------------------

func TestRebuildHandler_ExplicitRunIncomplete(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusRunning})
	writeStageSession(t, runDir, "s1")

	err := rebuildHandler(context.Background(), rebuildOptions{
		FlowArg: flowPath, RunID: "testflow-20260101-000000-aaaa",
	})
	if err == nil || !strings.Contains(err.Error(), "not completed") {
		t.Fatalf("want 'not completed' error, got %v", err)
	}
}

// --- an active run (live afm process holding the flock) ---------------------

func TestRebuildHandler_ActiveRunLocked(t *testing.T) {
	isolateHome(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	// Simulate a live `afm run` still holding the run's flock.
	store, err := implstate.Open(runDir, []string{"s1"})
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	defer store.Close()

	err = rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath})
	if err == nil {
		t.Fatal("expected error while run is locked by another process")
	}
	if !strings.Contains(err.Error(), "run") || !strings.Contains(err.Error(), "active") {
		t.Errorf("expected friendly ErrRunLocked message, got: %v", err)
	}
}

// --- stale "promoting" manifest from a prior attempt: warning, not error ----

func TestRebuildHandler_StalePromotingManifestWarns(t *testing.T) {
	isolateHome(t)
	withFakeMemoryPipeline(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	priorAttempt := filepath.Join(runDir, "memory-rebuild", "prior-attempt")
	if err := os.MkdirAll(priorAttempt, 0755); err != nil {
		t.Fatal(err)
	}
	priorManifest := filepath.Join(priorAttempt, "manifest.json")
	m := implmemorypipeline.NewRunningManifest(implmemorypipeline.OperationMeta{RunID: "testflow-20260101-000000-aaaa"})
	m.Status = implmemorypipeline.StatusPromoting
	if err := implmemorypipeline.WriteManifest(priorManifest, m); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath, DryRun: true}); err != nil {
			t.Fatalf("rebuildHandler: %v", err)
		}
	})
	if !strings.Contains(out, "unfinished promotion") {
		t.Fatalf("expected stale-promotion warning in stdout, got: %s", out)
	}
}

// --- headline guarantee: dry-run touches neither the FSM nor any target ----

func TestRebuildHandler_DryRun_NoFSMMutation(t *testing.T) {
	isolateHome(t)
	withFakeMemoryPipeline(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)
	runDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	eventsPath := filepath.Join(runDir, "events.jsonl")
	statePath := filepath.Join(runDir, "state.json")
	beforeEvents, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("read events.jsonl: %v", err)
	}
	beforeState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}

	memDir := filepath.Join(dir, "memory")
	stageTarget := filepath.Join(memDir, "s1.md")
	projectTarget := filepath.Join(memDir, "memory.md")

	if err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath, DryRun: true}); err != nil {
		t.Fatalf("rebuildHandler (dry-run): %v", err)
	}

	afterEvents, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("read events.jsonl after: %v", err)
	}
	afterState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state.json after: %v", err)
	}
	if !bytes.Equal(beforeEvents, afterEvents) {
		t.Errorf("events.jsonl mutated by dry-run rebuild:\nbefore=%q\nafter=%q", beforeEvents, afterEvents)
	}
	if !bytes.Equal(beforeState, afterState) {
		t.Errorf("state.json mutated by dry-run rebuild:\nbefore=%q\nafter=%q", beforeState, afterState)
	}

	if _, err := os.Stat(stageTarget); !os.IsNotExist(err) {
		t.Errorf("dry-run must not write the stage target %s (err=%v)", stageTarget, err)
	}
	if _, err := os.Stat(projectTarget); !os.IsNotExist(err) {
		t.Errorf("dry-run must not write the project target %s (err=%v)", projectTarget, err)
	}
}

// --- persistent --dir resolves runsDir/memory under it ----------------------

func TestRebuildHandler_PersistentDirResolvesRunsDir(t *testing.T) {
	isolateHome(t)
	withFakeMemoryPipeline(t)
	chdirTemp(t) // an unrelated cwd — the handler must NOT fall back to it
	custom := t.TempDir()

	prevRootDir := rootDir
	t.Cleanup(func() { rootDir = prevRootDir })
	rootDir = custom

	flowPath := writeFlowFile(t, custom, "flow.yaml", singleStageFlowYAML)
	runDir := mkRunCLI(t, filepath.Join(custom, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, runDir, "s1")

	if err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath, DryRun: true}); err != nil {
		t.Fatalf("rebuildHandler: %v", err)
	}

	// The attempt's work dir must have been allocated under the CUSTOM dir's run, proving
	// runsDir()/engine.ResolveMemoryDir honored rootDir rather than the process's actual cwd.
	matches, err := filepath.Glob(filepath.Join(runDir, "memory-rebuild", "*", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected exactly one manifest under custom --dir run, got %v", matches)
	}
}

// --- --worktree finds the run and resolves memory under .worktrees/<name> --

func TestRebuildHandler_WorktreeMissingFails(t *testing.T) {
	isolateHome(t)
	withFakeMemoryPipeline(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)

	err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath, Worktree: "feature-x", DryRun: true})
	if err == nil {
		t.Fatal("rebuildHandler: expected an error for a missing worktree, got nil")
	}
	if !strings.Contains(err.Error(), "feature-x") {
		t.Errorf("error should name the worktree, got: %v", err)
	}
	if !strings.Contains(err.Error(), filepath.Join(dir, ".worktrees", "feature-x")) {
		t.Errorf("error should name the expected path, got: %v", err)
	}
	// No manifest written anywhere under .afm/runs — the failure happened before any run was even looked up.
	matches, _ := filepath.Glob(filepath.Join(dir, ".afm", "runs", "*", "memory-rebuild", "*", "manifest.json"))
	if len(matches) != 0 {
		t.Errorf("expected no manifest to be written, got %v", matches)
	}
}

func TestRebuildHandler_WorktreeUsesWorktreeRunsAndMemoryDir(t *testing.T) {
	isolateHome(t)
	withFakeMemoryPipeline(t)
	dir := chdirTemp(t)
	flowPath := writeFlowFile(t, dir, "flow.yaml", singleStageFlowYAML)

	wtPath := filepath.Join(dir, ".worktrees", "feature-x")
	if err := os.MkdirAll(wtPath, 0755); err != nil {
		t.Fatal(err)
	}

	// A plain-flow-name run (must NOT be picked when --worktree is given) and a feature-x run (must be).
	plainRunDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "testflow-20260101-000000-aaaa",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, plainRunDir, "s1")
	wtRunDir := mkRunCLI(t, filepath.Join(dir, ".afm", "runs"), "feature-x-20260102-000000-bbbb",
		map[string]state.StageStatus{"s1": state.StatusDone})
	writeStageSession(t, wtRunDir, "s1")

	if err := rebuildHandler(context.Background(), rebuildOptions{FlowArg: flowPath, Worktree: "feature-x", DryRun: true}); err != nil {
		t.Fatalf("rebuildHandler: %v", err)
	}

	matches, err := filepath.Glob(filepath.Join(wtRunDir, "memory-rebuild", "*", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected exactly one manifest under the feature-x run, got %v", matches)
	}
	manifest, err := implmemorypipeline.LoadManifest(matches[0])
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if manifest.RunID != filepath.Base(wtRunDir) {
		t.Errorf("manifest RunID = %q, want %q", manifest.RunID, filepath.Base(wtRunDir))
	}
	if manifest.RootDir != wtPath {
		t.Errorf("manifest RootDir = %q, want %q", manifest.RootDir, wtPath)
	}
	wantMemDir := filepath.Join(wtPath, "memory")
	if manifest.MemoryDir != wantMemDir {
		t.Errorf("manifest MemoryDir = %q, want %q", manifest.MemoryDir, wantMemDir)
	}

	// Control: no manifest was ever written under the plain-flow-name run.
	plainMatches, _ := filepath.Glob(filepath.Join(plainRunDir, "memory-rebuild", "*", "manifest.json"))
	if len(plainMatches) != 0 {
		t.Errorf("expected no manifest under the plain-flow-name run, got %v", plainMatches)
	}
}

// --- Task 12: commit path hardening -----------------------------------

// initGitRepoCLI initializes a git repo in a fresh t.TempDir() with a local user.email/name configured, so
// commits work without touching global git config. Returns the repo root.
func initGitRepoCLI(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}} {
		testenv.Git(t, repo, args...)
	}
	return repo
}

func TestEffectiveCommit_Matrix(t *testing.T) {
	commitTrue := &flow.Flow{Memory: flow.MemoryConfig{Commit: true}}
	commitFalse := &flow.Flow{Memory: flow.MemoryConfig{Commit: false}}

	cases := []struct {
		name string
		o    rebuildOptions
		f    *flow.Flow
		want bool
	}{
		{"--commit wins over config false", rebuildOptions{CommitSet: true, Commit: true}, commitFalse, true},
		{"--no-commit wins over config true", rebuildOptions{CommitSet: true, Commit: false}, commitTrue, false},
		{"no flag, config true", rebuildOptions{}, commitTrue, true},
		{"no flag, config false", rebuildOptions{}, commitFalse, false},
		{"dry-run forces false even with --commit", rebuildOptions{DryRun: true, CommitSet: true, Commit: true}, commitTrue, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := effectiveCommit(c.o, c.f); got != c.want {
				t.Errorf("effectiveCommit(%+v, commit=%v) = %v, want %v", c.o, c.f.Memory.Commit, got, c.want)
			}
		})
	}
}

func TestCommitPreflight_RejectsPreStagedChangesUnderMemDir(t *testing.T) {
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "memory")
	if err := os.MkdirAll(memDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	testenv.Git(t, repo, "add", "memory")

	if err := commitPreflight(memDir); err == nil {
		t.Fatal("expected error for pre-staged changes under memDir")
	}
}

// afm started from a git hook inherits the hook's GIT_DIR: the preflight must still look at the memory repository.
func TestCommitPreflight_IgnoresTheCallersGitEnvironment(t *testing.T) {
	caller := initGitRepoCLI(t)
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "memory")
	if err := os.MkdirAll(memDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	testenv.Git(t, repo, "add", "memory")
	t.Setenv("GIT_DIR", filepath.Join(caller, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(caller, ".git", "index"))

	err := commitPreflight(memDir)
	if err == nil || !strings.Contains(err.Error(), "already has staged changes") {
		t.Fatalf("the staged change in the memory repository was missed: %v", err)
	}
}

func TestCommitPreflight_ClonesCleanlyWhenNothingStaged(t *testing.T) {
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "memory")
	if err := os.MkdirAll(memDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memDir, "memory.md"), []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Not staged (no `git add`) -> preflight must pass.
	if err := commitPreflight(memDir); err != nil {
		t.Fatalf("commitPreflight: %v", err)
	}
}

func TestCommitPreflight_WorksWhenMemDirDoesNotExistYet(t *testing.T) {
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "does", "not", "exist", "memory")

	if err := commitPreflight(memDir); err != nil {
		t.Fatalf("commitPreflight on a not-yet-created memDir: %v", err)
	}
	if _, err := os.Stat(memDir); !os.IsNotExist(err) {
		t.Fatal("commitPreflight must not create memDir")
	}
}

func TestCommitPreflight_NonGitAncestorIsNoOp(t *testing.T) {
	// Not inside any git repo at all -> preflight defers to the real commit
	// attempt to surface the error, not itself.
	dir := t.TempDir()
	memDir := filepath.Join(dir, "memory")
	if err := commitPreflight(memDir); err != nil {
		t.Fatalf("commitPreflight outside any repo should be a no-op, got: %v", err)
	}
}

// newAwaitingCommitManifest writes a manifest already parked at StatusAwaitingCommit — the exact state
// maybeCommit receives it in from rebuildHandler.
func newAwaitingCommitManifest(t *testing.T, manifestPath, runID string) {
	t.Helper()
	m := implmemorypipeline.NewRunningManifest(implmemorypipeline.OperationMeta{RunID: runID})
	m.Status = implmemorypipeline.StatusAwaitingCommit
	if err := implmemorypipeline.WriteManifest(manifestPath, m); err != nil {
		t.Fatal(err)
	}
}

func TestMaybeCommit_FailureMarksManifestFailed(t *testing.T) {
	// memDir does not exist and is not a git repo -> CommitPaths' own `git
	// add -- <path>` fails immediately (a real error, not "no diff").
	dir := t.TempDir()
	memDir := filepath.Join(dir, "memory")
	manifestPath := filepath.Join(dir, "manifest.json")
	newAwaitingCommitManifest(t, manifestPath, "testflow-20260101-000000-aaaa")

	report := implmemorypipeline.Report{
		RunID: "testflow-20260101-000000-aaaa",
		Targets: []implmemorypipeline.TargetResult{
			{FinalPath: filepath.Join(memDir, "memory.md"), Changed: true, Published: true},
		},
	}

	err := maybeCommit(memDir, report, manifestPath)
	if err == nil || !strings.Contains(err.Error(), "memory files updated but commit failed") {
		t.Fatalf("want 'memory files updated but commit failed' error, got %v", err)
	}

	got, lerr := implmemorypipeline.LoadManifest(manifestPath)
	if lerr != nil {
		t.Fatalf("LoadManifest: %v", lerr)
	}
	// Commit failure must mark the manifest failed with its error and FinishedAt.
	if got.Status != implmemorypipeline.StatusFailed {
		t.Fatalf("want manifest Status=%q, got %q", implmemorypipeline.StatusFailed, got.Status)
	}
	if len(got.Errors) == 0 {
		t.Fatal("want the commit error appended to manifest Errors")
	}
	if got.FinishedAt == "" {
		t.Fatal("want manifest FinishedAt set on commit failure")
	}
}

func TestMaybeCommit_SuccessRecordsCommitCreatedAndSHA(t *testing.T) {
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "memory")
	if err := os.MkdirAll(memDir, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(memDir, "memory.md")
	if err := os.WriteFile(target, []byte("# rules\n"), 0644); err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	newAwaitingCommitManifest(t, manifestPath, "testflow-20260101-000000-aaaa")

	report := implmemorypipeline.Report{
		RunID: "testflow-20260101-000000-aaaa",
		Targets: []implmemorypipeline.TargetResult{
			{FinalPath: target, Changed: true, Published: true},
			// An unpublished/unchanged target must not be swept into the
			// commit's pathspec.
			{FinalPath: filepath.Join(memDir, "other.md"), Changed: false, Published: false},
		},
	}

	if err := maybeCommit(memDir, report, manifestPath); err != nil {
		t.Fatalf("maybeCommit: %v", err)
	}

	got, err := implmemorypipeline.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if !got.CommitCreated {
		t.Fatal("want manifest CommitCreated=true")
	}
	if got.CommitSHA == "" {
		t.Fatal("want manifest CommitSHA populated")
	}
	if got.CommitError != "" {
		t.Fatalf("want no CommitError on success, got %q", got.CommitError)
	}
}

func TestMaybeCommit_NoPublishedChangesIsNoOp(t *testing.T) {
	repo := initGitRepoCLI(t)
	memDir := filepath.Join(repo, "memory")
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	newAwaitingCommitManifest(t, manifestPath, "testflow-20260101-000000-aaaa")

	report := implmemorypipeline.Report{
		RunID: "testflow-20260101-000000-aaaa",
		Targets: []implmemorypipeline.TargetResult{
			{FinalPath: filepath.Join(memDir, "memory.md"), Changed: false, Published: false},
		},
	}

	if err := maybeCommit(memDir, report, manifestPath); err != nil {
		t.Fatalf("maybeCommit: %v", err)
	}
	got, err := implmemorypipeline.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if got.CommitCreated {
		t.Fatal("want CommitCreated=false when nothing was published")
	}
	if got.Status != implmemorypipeline.StatusAwaitingCommit {
		t.Fatalf("manifest status must be untouched when there's nothing to commit, got %q", got.Status)
	}
}
