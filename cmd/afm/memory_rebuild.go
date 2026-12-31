package main

import (
	implexecutor "github.com/akopichin/afm-engine/engine/inspection/executor"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"

	"github.com/akopichin/afm/contracts/state"

	orchestrator "github.com/akopichin/afm/contracts/control"

	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/akopichin/afm-engine/engine"
	implmemorypipeline "github.com/akopichin/afm-engine/engine/inspection/memorypipeline"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/gitcmd"
	"github.com/akopichin/afm/contracts/memory"
	"github.com/akopichin/afm/contracts/worktree"
	"github.com/akopichin/afm/pkg/childenv"
	"github.com/akopichin/afm/pkg/stagepack"
	"github.com/spf13/cobra"
)

type rebuildOptions struct {
	FlowArg, RunID, Worktree string
	DryRun, ForceReflect     bool
	CommitSet, Commit        bool
}

// Тесты подменяют, чтобы не запускать реального агента.
var newRebuildPipeline = func(p implmemorypipeline.Prompts, a implmemorypipeline.AgentConfig) *implmemorypipeline.Pipeline {
	return implmemorypipeline.New(p, a)
}

// Порядок локов: run, затем memory.
var rebuildHandler = func(ctx context.Context, o rebuildOptions) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	home, _ := os.UserHomeDir()
	cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
	if err != nil {
		return err
	}

	var flowArgs []string
	if o.FlowArg != "" {
		flowArgs = []string{o.FlowArg}
	} // nil: resolveFlowPath сканирует flowsDir()
	flowPath, err := resolveFlowPath(flowArgs)
	if err != nil {
		return err
	}
	f, packs, err := loadFlow(ctx, flowPath, "")
	if err != nil {
		return err
	}
	cfg = stagepack.MergeConfig(cfg, packs)
	if !f.MemoryEnabled() {
		return fmt.Errorf("flow %q has no memory.path — nothing to build", f.Name)
	}
	if !hasWritableTarget(f) {
		return errors.New("no writable memory target (need a stage with reflect.mode w|rw)")
	}

	// Корень нужен абсолютный, хотя `afm run` при пустом root_dir оставляет агентам CWD процесса.
	agentRoot, err := engine.AbsoluteAgentRoot(rootDir, f)
	if err != nil {
		return err
	}
	// --worktree переносит и агентский корень, и поиск рана внутрь ворктри, где память реально писалась.
	if o.Worktree != "" {
		base, err := engine.WorktreeBase(rootDir, f) // тот же анкор, что у `afm run`
		if err != nil {
			return err
		}
		p, err := worktree.PlanFor(base, o.Worktree)
		if err != nil {
			return err
		}
		if _, statErr := os.Stat(p.Path); statErr != nil {
			return fmt.Errorf("worktree %q not found at %s: %w", o.Worktree, p.Path, statErr)
		}
		agentRoot = p.Path
	}
	memDir, err := engine.ResolveMemoryDir(rootDir, agentRoot, f)
	if err != nil {
		return err
	}

	runName := runNameFor(o.Worktree, f.Name)
	stageIDs := stageIDsOf(f)
	var runDir string
	if o.RunID != "" {
		runDir, err = resolveExplicitRunDir(runsDir(), runName, o.RunID)
	} else {
		runDir, err = implstate.FindLatestCompletedRunDir(runsDir(), runName, stageIDs)
		if err != nil {
			subject := fmt.Sprintf("flow %q", f.Name)
			if o.Worktree != "" {
				subject += fmt.Sprintf(" in worktree %q", o.Worktree)
			}
			return fmt.Errorf("find a completed run of %s in %s: %w", subject, runsDir(), err)
		}
	}
	if err != nil {
		return err
	}

	// Re-exec в Docker до захвата любого лока.
	absFlowPath, err := filepath.Abs(flowPath)
	if err != nil {
		return fmt.Errorf("resolve flow path: %w", err)
	}
	if err := rebuildDockerReExec(cfg, o, absFlowPath, agentRoot, memDir, runDir); err != nil {
		return err
	}

	runLock, err := implstate.TryLockRun(runDir)
	if err != nil {
		if errors.Is(err, implstate.ErrRunLocked) {
			return fmt.Errorf("run %s is active; stop `afm run` or wait", filepath.Base(runDir))
		}
		return err
	}
	defer runLock.Close() //nolint:errcheck

	rs, err := implstate.LoadRunState(runDir)
	if err != nil {
		return err
	}
	// Явный --run не фильтруется резолвером, поэтому AllDone и набор стадий проверяются независимо.
	if !rs.AllDone() {
		return fmt.Errorf("run %s is not completed (some stages are not done)", filepath.Base(runDir))
	}
	if err := checkStageSetMatchesExact(rs, stageIDs); err != nil {
		return err
	}

	// Commit preflight до дорогого capture.
	commit := effectiveCommit(o, f)
	if commit {
		if err := commitPreflight(memDir); err != nil {
			return err
		}
	}

	if warns := implmemorypipeline.ScanUnfinishedPromotions(runDir); len(warns) > 0 {
		fmt.Printf("warning: previous rebuild left an unfinished promotion in %v; re-running rebuilds cleanly\n", warns)
	}

	prompts, err := engine.LoadPrompts(cfg.PromptsDir)
	if err != nil {
		return err
	}

	// Wrapper'ы доступны только внутри собственного Docker re-exec с afm-транспортом.
	var wrapperSpecs []docker.WrapperSpec
	generatedAgents := map[string]bool{}
	// Врапперы зависят от транспорта docker.ReExec: только собственный re-exec afm, не чужой контейнер.
	if config.ReExecedIntoContainer() && cfg.Docker.IsAutoShim() {
		if err := cfg.Docker.ValidateAgents(); err != nil {
			return err
		}
		used := docker.UsedRecipeCommands(nil, cfg.Client.Command, cfg.Docker.Agents)
		for cmd := range used {
			generatedAgents[cmd] = true
			wrapperSpecs = append(wrapperSpecs, engine.BuildWrapperSpec(cmd, cfg.Docker.Agents[cmd], cfg.Client.IsClaudeBare()))
		}
	}
	var wrapperDir string
	if len(wrapperSpecs) > 0 {
		wd, err := docker.CreateWrappers(wrapperSpecs)
		if err != nil {
			return fmt.Errorf("create wrappers: %w", err)
		}
		wrapperDir = wd
		defer os.RemoveAll(wd) //nolint:errcheck
	}

	agentCfg := implmemorypipeline.AgentConfig{
		Command:     cfg.Client.Command,
		ExtraArgs:   cfg.Client.ExtraArgs,
		WrapperDir:  implexecutor.WrapperDirFor(cfg.Client.Command, wrapperDir, generatedAgents),
		RootDir:     agentRoot,
		IdleTimeout: cfg.Executor.IdleTimeout,
		Debug:       debugEnabled,
		Reasoning:   cfg.Client.Reasoning,
	}

	work, err := implmemorypipeline.NewUniqueAttemptDir(filepath.Join(runDir, "memory-rebuild"), newAttemptID)
	if err != nil {
		return err
	}
	agentCfg.RunDir = work // debug.log остаётся в рабочей директории попытки
	pipe := newRebuildPipeline(
		implmemorypipeline.Prompts{Reflect: prompts.Reflect, Aggregate: prompts.Aggregate, Prioritize: prompts.Prioritize, Update: prompts.Update},
		agentCfg)

	fmt.Printf("using current flow definition and current prompts for historical run %s\n", filepath.Base(runDir))
	manifestPath := filepath.Join(work, "manifest.json")
	meta := buildOperationMeta(cfg, f, flowPath, runDir, agentRoot, memDir, prompts, commit)

	// Манифест "running"; defer переводит нетерминальный в failed/cancelled при раннем возврате.
	if err := implmemorypipeline.WriteManifest(manifestPath, implmemorypipeline.NewRunningManifest(meta)); err != nil {
		return err
	}
	var finalErr error
	defer implmemorypipeline.FinalizeManifestOnExit(manifestPath, &finalErr, ctx)

	// Capture идёт без лока памяти.
	datasets, err := pipe.CaptureAll(ctx, implmemorypipeline.CaptureRequest{
		RunDir: runDir, WorkDir: work, Stages: f.Stages, ForceReflect: o.ForceReflect, ManifestPath: manifestPath})
	if err != nil {
		finalErr = err
		return fmt.Errorf("capture failed (see %s): %w", work, err)
	}

	// Под локом памяти: повторный commit-preflight, finalize, коммит.
	memLock, err := implmemorypipeline.AcquireMemoryLock(ctx, memDir)
	if err != nil {
		finalErr = err
		return err
	}
	defer memLock.Close() //nolint:errcheck
	if commit {
		if err := commitPreflight(memDir); err != nil {
			finalErr = err
			return err
		}
	}

	report, err := pipe.Finalize(ctx, implmemorypipeline.FinalizeRequest{
		Meta: meta, RunDir: runDir, WorkDir: work, MemoryDir: memDir, Stages: f.Stages, Memory: f.Memory,
		Datasets: datasets, DryRun: o.DryRun, ManifestPath: manifestPath})
	if err != nil {
		finalErr = err
		return fmt.Errorf("rebuild failed (see %s): %w", work, err)
	}
	printReport(report, o.DryRun)

	if o.DryRun {
		return nil // манифест уже "dry_run" из Finalize, defer его не тронет
	}
	if commit {
		if err := maybeCommit(memDir, report, manifestPath); err != nil {
			finalErr = err
			return err
		}
	}
	return implmemorypipeline.MarkManifestCompleted(manifestPath)
}

// Нужна не-script стадия с write-reflect; одного memory.mode:w недостаточно.
func hasWritableTarget(f *flow.Flow) bool {
	for _, s := range f.Stages {
		if s.Reflect != nil && s.Reflect.CanWrite() && !s.IsScript() {
			return true
		}
	}
	return false
}

func stageIDsOf(f *flow.Flow) []string {
	ids := make([]string, len(f.Stages))
	for i, s := range f.Stages {
		ids[i] = s.ID
	}
	return ids
}

func checkStageSetMatchesExact(rs state.RunState, stageIDs []string) error {
	want := make(map[string]bool, len(stageIDs))
	for _, id := range stageIDs {
		want[id] = true
	}
	var missing, extra []string
	for id := range want {
		if _, ok := rs.Stages[id]; !ok {
			missing = append(missing, id)
		}
	}
	for id := range rs.Stages {
		if !want[id] {
			extra = append(extra, id)
		}
	}
	if len(missing) == 0 && len(extra) == 0 {
		return nil
	}
	slices.Sort(missing)
	slices.Sort(extra)
	return fmt.Errorf("run stage set does not match current flow: missing %v, extra %v", missing, extra)
}

func newAttemptID() string {
	ts := time.Now().UTC().Format("20060102-150405")
	b := make([]byte, 1)
	_, _ = rand.Read(b)
	return ts + "-" + hex.EncodeToString(b)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func buildOperationMeta(cfg config.Config, f *flow.Flow, flowPath, runDir, agentRoot, memDir string, prompts orchestrator.Prompts, effectiveCommit bool) implmemorypipeline.OperationMeta {
	flowSHA := ""
	if data, err := os.ReadFile(flowPath); err == nil {
		flowSHA = sha256Hex(data)
	}
	return implmemorypipeline.OperationMeta{
		RunID:           filepath.Base(runDir),
		RunPath:         runDir,
		FlowPath:        flowPath,
		FlowSHA256:      flowSHA,
		RootDir:         agentRoot,
		MemoryDir:       memDir,
		MemoryMode:      f.Memory.Mode,
		MaxRules:        f.Memory.MaxRules,
		EffectiveCommit: effectiveCommit,
		PromptsDir:      cfg.PromptsDir,
		PromptSHA256: map[string]string{
			implmemorypipeline.KindReflect:    sha256Hex([]byte(prompts.Reflect)),
			implmemorypipeline.KindAggregate:  sha256Hex([]byte(prompts.Aggregate)),
			implmemorypipeline.KindPrioritize: sha256Hex([]byte(prompts.Prioritize)),
			implmemorypipeline.KindUpdate:     sha256Hex([]byte(prompts.Update)),
		},
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

// Никогда не печатает stdout агента, промпты или диалог.
func printReport(report implmemorypipeline.Report, dryRun bool) {
	changed := 0
	for _, t := range report.Targets {
		if t.Changed {
			changed++
		}
	}
	fmt.Printf("memory rebuild: %d dataset(s), %d target(s), %d changed\n",
		len(report.Datasets), len(report.Targets), changed)
	for _, t := range report.Targets {
		if !t.Changed {
			continue
		}
		verb := "changed"
		if dryRun {
			verb = "would change"
		}
		fmt.Printf("  %s %s (%s)\n", verb, t.FinalPath, t.Label)
		if t.Diff != "" {
			fmt.Print(t.Diff)
		}
	}
	if changed == 0 {
		fmt.Println("memory rebuild: no changes")
	}
}

// --commit/--no-commit важнее flow.yaml; --dry-run всегда выключает коммит.
func effectiveCommit(o rebuildOptions, f *flow.Flow) bool {
	if o.DryRun {
		return false
	}
	if o.CommitSet {
		return o.Commit
	}
	return f.Memory.Commit
}

// Запрещает чужие staged-изменения до запуска конвейера.
func commitPreflight(memDir string) error {
	ancestor := nearestExistingAncestor(memDir)
	if err := gitInRepo(ancestor, "rev-parse", "--show-toplevel").Run(); err != nil {
		return nil // не git-репозиторий: коммит позже даст свою ошибку
	}
	diffCmd := gitInRepo(ancestor, "diff", "--cached", "--quiet", "--", memDir)
	if err := diffCmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return fmt.Errorf("memory dir %s already has staged changes; commit or unstage them first, or pass --no-commit", memDir)
		}
		return fmt.Errorf("git diff --cached preflight failed: %w", err)
	}
	return nil
}

// Без GIT_* (afm из git-хука смотрел бы в чужой репозиторий) и без transport-секретов.
func gitInRepo(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = childenv.StripTransport(gitcmd.SanitizeEnv(os.Environ()))
	return cmd
}

// memDir may not exist yet.
func nearestExistingAncestor(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	cur := abs
	for {
		if _, err := os.Stat(cur); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}

// Коммитит только изменённые цели явным списком путей, не весь memDir.
func maybeCommit(memDir string, report implmemorypipeline.Report, manifestPath string) error {
	var paths []string
	for _, t := range report.Targets {
		if t.Changed && t.Published {
			paths = append(paths, t.FinalPath)
		}
	}
	if len(paths) == 0 {
		return nil
	}

	committed, sha, commitErr := memory.CommitPaths(memDir, fmt.Sprintf("chore(memory): rebuild from %s", report.RunID), paths)

	m, lerr := implmemorypipeline.LoadManifest(manifestPath)
	if lerr != nil {
		// Манифест нечитаем: ошибка коммита, если есть, важнее.
		if commitErr != nil {
			return fmt.Errorf("memory files updated but commit failed: %w", commitErr)
		}
		return fmt.Errorf("commit succeeded but manifest is unreadable: %w", lerr)
	}

	if commitErr != nil {
		m.Status = implmemorypipeline.StatusFailed
		m.Errors = append(m.Errors, commitErr.Error())
		m.CommitError = commitErr.Error()
		m.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = implmemorypipeline.WriteManifest(manifestPath, m)
		return fmt.Errorf("memory files updated but commit failed: %w", commitErr)
	}

	m.CommitCreated = committed
	m.CommitSHA = sha
	_ = implmemorypipeline.WriteManifest(manifestPath, m)
	return nil
}

// A flag forces its side only when passed with value true.
func parseCommitFlags(cmd *cobra.Command) (commitSet, commit bool, err error) {
	var commitForced, noCommitForced bool
	if cmd.Flags().Changed("commit") {
		v, _ := cmd.Flags().GetBool("commit")
		commitForced = v
	}
	if cmd.Flags().Changed("no-commit") {
		v, _ := cmd.Flags().GetBool("no-commit")
		noCommitForced = v
	}
	if commitForced && noCommitForced {
		return false, false, errors.New("--commit and --no-commit are mutually exclusive")
	}
	if commitForced {
		return true, true, nil
	}
	if noCommitForced {
		return true, false, nil
	}
	return false, false, nil
}

func newMemoryRebuildCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rebuild [flow.yaml]",
		Short: "Rebuild agent memory from a completed run's session logs",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			commitSet, commitVal, err := parseCommitFlags(cmd)
			if err != nil {
				return err
			}
			o := rebuildOptions{CommitSet: commitSet, Commit: commitVal}
			o.DryRun, _ = cmd.Flags().GetBool("dry-run")
			o.ForceReflect, _ = cmd.Flags().GetBool("force-reflect")
			o.RunID, _ = cmd.Flags().GetString("run")
			o.Worktree, _ = cmd.Flags().GetString("worktree")
			if len(args) == 1 {
				o.FlowArg = args[0]
			}
			return rebuildHandler(cmd.Context(), o)
		},
	}
	cmd.Flags().String("run", "", "explicit run id (default: latest completed run of the flow)")
	cmd.Flags().Bool("dry-run", false, "show diffs without writing memory or committing")
	cmd.Flags().Bool("force-reflect", false, "regenerate reflect datasets from logs")
	cmd.Flags().Bool("commit", false, "git-commit changed memory files")
	cmd.Flags().Bool("no-commit", false, "do not git-commit even if the flow enables it")
	cmd.Flags().String("worktree", "", "worktree/branch name (default: flow name); finds the run and resolves memory.path under .worktrees/<name>")
	return cmd
}

// name: имя флоу или значение --worktree, как в resolveRun.
func resolveExplicitRunDir(runsBase, name, id string) (string, error) {
	if id == "" || filepath.Base(id) != id || id == "." || id == parentDir ||
		strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("invalid run id %q: must be a bare run directory name", id)
	}
	if !implstate.RunIDBelongsTo(id, name) {
		return "", fmt.Errorf("run id %q does not belong to %q", id, name)
	}
	dir := filepath.Join(runsBase, id)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("run %q not found (or not a real directory) under %s", id, runsBase)
	}
	return dir, nil
}
