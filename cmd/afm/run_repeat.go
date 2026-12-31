package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net"
	"os"
	"reflect"
	"sync"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/pkg/stagepack"
)

// Вкладку не ждём: следующий цикл поднимет dashboard на том же порту, открытая вкладка найдёт новый run ID.
var interCycleDrainGrace = dashboardExitGraceMinimum

// Seam для тестов.
var executeCycle = executeFlow

type cycleResult struct {
	RunID string
	// Ран продолжил журнал, найденный при старте, а не создан этим процессом.
	Resumed bool
	// run_finished и все стадии done: ран с failed-стадией тоже возвращает nil из orch.Run().
	Completed bool
	// Не nil запрещает следующий цикл repeat.
	Budget *engine.BudgetOutcome
	// Следующий цикл получает ту же задачу, даже взятую из task.md.
	Task string
	// Ран не дренирован или не закрыт: следующего цикла нет, выход не 0.
	StopErr error
}

type cycleLoop struct {
	flowPath string
	// Снимки пакетов первого цикла служат всем: новая версия приходит только с перезапуском afm run.
	packs stagepack.Resolved
	// Только для первого цикла.
	packChanges []stagepack.Change
	// Без рецептов пакетов обычного флоу: каждый цикл добавляет свои. Рецепты пайплайна уже здесь.
	cfg             config.Config
	limits          limitFlags // уже в cfg; здесь, чтобы лимиты флоу их не перекрыли
	launch          launchMode
	worktreeName    string
	noWorktree      bool
	worktreeDir     string
	requireApproval bool
	exitOnFail      bool
	forceNewRun     bool             // clear-флаги: первый цикл не продолжает чужой ран
	resumeRun       *engine.SavedRun // единственный ран, который может продолжить первый цикл; nil — любой
	// nil: из flowPath. Пакет читает тот же снимок, и flowPath для экспорта бюджета остаётся пустым.
	loadFlow func() (*flow.Flow, stagepack.Resolved, error)
	// nil вне --pipeline.
	binder     *pipelineBinder
	mcp        mcpSettings
	task       string // пусто: задачу продолженного рана читает executeFlow
	instanceID string
	registrar  *runRegistrar
	listener   *net.TCPListener
}

// f: флоу первого цикла, с ним готовился контейнер и сверяется следующий. Один signal-контекст на все циклы.
// created, раны, созданные этим процессом: allowlist очистки. Очистка только после дренажа успешного цикла.
func (l cycleLoop) run(ctx context.Context, f *flow.Flow, hooks []lifecyclehooks.RegisteredHook) (created []string, err error) {
	// Код выхода решает исход цикла (130 между циклами), ошибка остановки лишь не даёт выйти с 0.
	var stopErr error
	var unfinished []string // раны, чьё удаление очисткой упало на полпути
	defer func() { err = withStopError(err, stopErr, os.Stderr) }()
	opts := runOptions{
		launch:          l.launch,
		requireApproval: l.requireApproval,
		exitOnFail:      l.exitOnFail,
		worktreeDir:     l.worktreeDir,
		forceNewRun:     l.forceNewRun,
		resumeRun:       l.resumeRun,
		flowPath:        l.flowPath,
		packs:           l.packs,
		packChanges:     l.packChanges,
		runName:         runNameFor(l.worktreeName, f.Name),
		pipeline:        l.binder,
		mcp:             l.mcp,
		task:            l.task,
		instanceID:      l.instanceID,
		registrar:       l.registrar,
		listener:        l.listener,
		// Один токен на процесс: следующему циклу нечем передать новый.
		ownerToken: sync.OnceValue(func() string { return processOwnerToken(l.cfg, os.Stdout) }),
	}
	if config.ReExecedIntoContainer() {
		var err error
		if opts.containerBrowser, err = takeContainerTransport(hooks); err != nil {
			return nil, err
		}
	}

	for completed := 0; ; {
		opts.cycle = completed + 1
		// Ранняя оценка выбирает только паузу dashboard; решение о следующем цикле ниже.
		var next cycleDecision
		opts.afterRun = func() bool {
			next = l.decideNext(ctx, f, opts.packs, hooks, opts.cycle)
			return next.continues()
		}
		res, err := executeCycle(ctx, f, cycleConfig(stagepack.MergeConfig(l.cfg, opts.packs), f, l.limits), hooks, opts)
		stopErr = res.StopErr
		if res.RunID != "" && !res.Resumed {
			created = append(created, res.RunID)
		}
		if err != nil {
			return created, err
		}
		if !f.Repeat.Enabled {
			return created, nil
		}
		if !res.Completed {
			return created, fmt.Errorf("cycle %d: run %s did not complete successfully; repeat stopped", opts.cycle, res.RunID)
		}
		if res.Budget != nil {
			fmt.Println("afm: repeat stopped: budget limit reached")
			if stopErr == nil {
				created, unfinished = prune(created, unfinished, f.Repeat.KeepRuns)
			}
			return created, nil
		}
		completed++
		early := next
		if next.continues() {
			// За паузу flow.yaml мог измениться: следующий ран решает свежее чтение перед run dir.
			next = l.decideNext(ctx, f, opts.packs, hooks, completed)
		}
		// Core держит результат до Ctrl+C: сигнал при финальной ранней оценке, штатный конец.
		finalHold := l.launch == launchCore && (early.stopReason != "" || early.err != nil)
		switch {
		// next может быть оценкой до паузы: Ctrl+C во время паузы между циклами должен дать прерывание.
		case ctx.Err() != nil && !finalHold:
			return created, runExitError(ctx, ctx.Err(), "")
		case next.err != nil:
			return created, next.err
		case next.stopReason != "":
			fmt.Printf("afm: repeat finished: %s\n", next.stopReason)
			if stopErr == nil {
				created, unfinished = prune(created, unfinished, f.Repeat.KeepRuns)
			}
			return created, nil
		case stopErr != nil:
			// Ран мог не завершить работу: следующий цикл поверх него не начинается.
			return created, nil
		}

		keepRuns := f.Repeat.KeepRuns // правило завершившегося цикла; created не включает новый ран
		opts.onRunCreated = func(string) { created, unfinished = prune(created, unfinished, keepRuns) }
		f, hooks, opts.packs, opts.packChanges = next.flow, next.hooks, next.packs, nil
		opts.forceNewRun, opts.resumeRun = true, nil // продолжать можно только ран первого входа процесса
		opts.previousRunID = res.RunID
		opts.task = res.Task
		fmt.Printf("afm: starting cycle %d\n", completed+1)
	}
}

// Нулевое значение (Ctrl+C): не продолжать и не называть причину.
type cycleDecision struct {
	flow  *flow.Flow
	hooks []lifecyclehooks.RegisteredHook
	packs stagepack.Resolved
	// Повторение закончено без ошибки (max_cycles или repeat выключен).
	stopReason string
	// flow.yaml невалиден или правка требует перезапуска afm run.
	err error
}

func (d cycleDecision) continues() bool { return d.flow != nil }

// Достигнутый max_cycles текущего flow flow.yaml не читает; иначе читается до создания run dir.
func (l cycleLoop) decideNext(ctx context.Context, f *flow.Flow, packs stagepack.Resolved, hooks []lifecyclehooks.RegisteredHook, done int) cycleDecision {
	if !repeatContinues(f.Repeat, done) {
		return cycleDecision{stopReason: fmt.Sprintf("max_cycles %d reached", f.Repeat.MaxCycles)}
	}
	if ctx.Err() != nil {
		return cycleDecision{}
	}
	return l.reload(f, packs, hooks, done)
}

func repeatContinues(r flow.RepeatConfig, completed int) bool {
	return r.Enabled && (r.MaxCycles == 0 || completed < r.MaxCycles)
}

// Непустой stopReason: конец без ошибки; всё это до создания run dir.
func (l cycleLoop) reload(prev *flow.Flow, prevPacks stagepack.Resolved, prevHooks []lifecyclehooks.RegisteredHook, completed int) cycleDecision {
	fail := func(cause error) cycleDecision {
		return cycleDecision{err: fmt.Errorf("cycle %d not started (%d completed): %w", completed+1, completed, cause)}
	}
	next, packs, err := l.readFlow()
	if err != nil {
		return fail(fmt.Errorf("parse flow: %w", err))
	}
	cfg := stagepack.MergeConfig(l.cfg, packs)
	if err := config.ValidateVerifySpecs(next, cfg); err != nil {
		return fail(fmt.Errorf("verify: %w", err))
	}
	switch {
	case !next.Repeat.Enabled:
		return cycleDecision{stopReason: fmt.Sprintf("repeat is disabled in %s", cmp.Or(l.flowPath, "the pipeline flow"))}
	case !repeatContinues(next.Repeat, completed):
		return cycleDecision{stopReason: fmt.Sprintf("max_cycles %d reached", next.Repeat.MaxCycles)}
	}
	// Each flow counts with its own packs' recipes, matching what the container started with.
	if err := l.checkReloadCompatible(prev, next, stagepack.MergeConfig(l.cfg, prevPacks), cfg); err != nil {
		return fail(err)
	}
	hooks := combineRunHooks(l.cfg, next)
	if config.ReExecedIntoContainer() {
		if err := carryHookEnv(prevHooks, hooks); err != nil {
			return fail(err)
		}
	}
	return cycleDecision{flow: next, hooks: hooks, packs: packs}
}

func (l cycleLoop) readFlow() (*flow.Flow, stagepack.Resolved, error) {
	var f *flow.Flow
	var packs stagepack.Resolved
	var err error
	if l.loadFlow != nil {
		f, packs, err = l.loadFlow()
	} else {
		f, packs, err = reloadFlow(l.flowPath, l.packs)
	}
	// Keep the launch's --no-worktree, or every reload would look like a worktree change.
	if err == nil && f != nil && l.noWorktree {
		disableWorktrees(f)
	}
	return f, packs, err
}

// Worktree и Docker-монтирование `afm run` создаёт один раз: их правки отклоняются.
func (l cycleLoop) checkReloadCompatible(prev, next *flow.Flow, prevCfg, nextCfg config.Config) error {
	if prev.Name != next.Name {
		return engine.RestartError("flow name changed from %q to %q", prev.Name, next.Name)
	}
	prevWorktrees := worktreesEnabled(l.worktreeName, prevCfg, prev)
	if nextWorktrees := worktreesEnabled(l.worktreeName, nextCfg, next); prevWorktrees != nextWorktrees {
		return engine.RestartError("worktrees changed from %t to %t", prevWorktrees, nextWorktrees)
	}
	if prevWorktrees {
		prevBase, err := engine.WorktreeBase(absRootDir(), prev)
		if err != nil {
			return err
		}
		nextBase, err := engine.WorktreeBase(absRootDir(), next)
		if err != nil {
			return err
		}
		if prevBase != nextBase {
			return engine.RestartError("root_dir changed the worktree base from %q to %q", prevBase, nextBase)
		}
	}
	if config.ReExecedIntoContainer() {
		return l.checkContainerReload(prev, next, prevCfg, nextCfg)
	}
	return nil
}

// Контейнер монтирует проект и команды один раз: другая Docker-проекция требует нового.
func (l cycleLoop) checkContainerReload(prev, next *flow.Flow, prevCfg, nextCfg config.Config) error {
	project := absRootDir()
	prevRoot, err := engine.AbsoluteAgentRoot(project, prev)
	if err != nil {
		return err
	}
	nextRoot, err := engine.AbsoluteAgentRoot(project, next)
	if err != nil {
		return err
	}
	if nextRoot != prevRoot && !engine.IsSubPath(project, nextRoot) {
		return engine.RestartError("root_dir %q is outside the Docker-mounted project %q and needs a new mount", nextRoot, project)
	}
	// Saved tasks were prepared at start; compare only what the flows need.
	prevProj, err := engine.ProjectDocker(prev, prevCfg, nil)
	if err != nil {
		return err
	}
	nextProj, err := engine.ProjectDocker(next, nextCfg, nil)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(prevProj, nextProj) {
		return engine.RestartError("agent commands, docker recipes or Codex state changed, but the container mounts are fixed")
	}
	return l.checkSkillLibrariesChecked(next, nextCfg, project)
}

// Совпадение пути библиотеки на хосте и здесь проверяется только на хосте: новой нужен перезапуск.
func (l cycleLoop) checkSkillLibrariesChecked(next *flow.Flow, cfg config.Config, project string) error {
	base, err := engine.EffectiveRoot(project, l.worktreeDir, next)
	if err != nil {
		return err
	}
	return engine.CheckedByHost(engine.SkillLibraryDirs(engine.PlannedSkillRun(next, cfg, base, nil)))
}

// Одноразовый transport хоста читается один раз и удаляется из окружения.
func takeContainerTransport(hooks []lifecyclehooks.RegisteredHook) (*browser.Descriptor, error) {
	if err := engine.ResolveLifecycleEnv(absRootDir(), hooks); err != nil {
		return nil, err
	}
	desc := descriptorFromEnv()
	// afm's own children (dashboard git, gitcmd) must not inherit the secrets.
	lifecyclehooks.UnsetTransportVars()
	browser.UnsetTransportVars()
	return desc, nil
}

// В контейнере transport уже удалён, поэтому хуки с env (ID, слой, спецификация, порядок) должны совпасть.
func carryHookEnv(prev, next []lifecyclehooks.RegisteredHook) error {
	prevIdx, nextIdx := envHookIndexes(prev), envHookIndexes(next)
	if len(prevIdx) != len(nextIdx) {
		return engine.RestartError("the set of lifecycle hooks with env changed (%d -> %d)", len(prevIdx), len(nextIdx))
	}
	for i, ni := range nextIdx {
		p, n := prev[prevIdx[i]], next[ni]
		if p.Hook.ID != n.Hook.ID || p.StageID != n.StageID || !maps.Equal(p.Hook.Env, n.Hook.Env) {
			return engine.RestartError("lifecycle hook %q with env changed", n.Hook.ID)
		}
	}
	for i, ni := range nextIdx {
		next[ni].Hook.ResolvedEnv = prev[prevIdx[i]].Hook.ResolvedEnv
	}
	return nil
}

func envHookIndexes(hooks []lifecyclehooks.RegisteredHook) []int {
	var idx []int
	for i, h := range hooks {
		if len(h.Hook.Env) > 0 {
			idx = append(idx, i)
		}
	}
	return idx
}
