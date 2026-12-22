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

// interCycleDrainGrace — сколько dashboard держит финальное состояние рана между циклами repeat. Вкладку
// не ждём: следующий цикл поднимет dashboard на том же порту, а открытая вкладка найдёт новый run ID сама.
var interCycleDrainGrace = dashboardExitGraceMinimum

// executeCycle — seam для тестов: один проход флоу.
var executeCycle = executeFlow

// cycleResult — итог одного прохода флоу после записи EndRun.
type cycleResult struct {
	RunID string
	// Resumed — ран продолжил журнал, найденный при старте процесса, а не создан этим процессом.
	Resumed bool
	// Completed — журнал рана содержит run_finished и все стадии done. orch.Run()==nil этого не гарантирует:
	// ран с failed-стадией тоже возвращает nil.
	Completed bool
	// Budget — как бюджет повлиял на ран; не nil запрещает следующий цикл repeat.
	Budget *engine.BudgetOutcome
	// Task — задача, с которой прошёл ран: следующий цикл получает её же, даже если её взяли из task.md.
	Task string
	// StopErr — остановка прохода не дренировала или не закрыла ран: следующего цикла нет, процесс не выходит с 0.
	StopErr error
}

// cycleLoop — всё, что неизменно между циклами одного процесса `afm run`.
type cycleLoop struct {
	flowPath string // определяется один раз до первого цикла
	// packs — флоу первого цикла с развёрнутыми пакетами стадий. Их снимки служат всем циклам процесса: ref
	// заново не решается, новая версия пакета приходит только с перезапуском afm run.
	packs stagepack.Resolved
	// packChanges — изменения пакетов стадий рана, который продолжает первый цикл; следующим циклам их не сообщают.
	packChanges []stagepack.Change
	// cfg — CLI > config без рецептов пакетов стадий обычного флоу: каждый цикл добавляет рецепты пакетов своего
	// флоу, а max_parallel флоу накладывается заново. Флоу пайплайна между циклами не меняется, его рецепты уже здесь.
	cfg             config.Config
	cliMaxParallel  bool // --max-parallel задан и сильнее max_parallel флоу
	launch          launchMode
	worktreeName    string
	noWorktree      bool
	worktreeDir     string
	requireApproval bool
	exitOnFail      bool
	forceNewRun     bool // clear-флаги: первый цикл не продолжает чужой ран
	// loadFlow перечитывает флоу перед следующим циклом; nil — из flowPath. Пакет читает тот же снимок, поэтому
	// пути его skills_dir не теряются, а путь экспорта бюджета (flowPath) остаётся пустым.
	loadFlow func() (*flow.Flow, stagepack.Resolved, error)
	// binder связывает каждый ран пакета с его снимком; nil вне --pipeline.
	binder *pipelineBinder
	mcp    mcpSettings
	task   string // начальная задача --task; пусто — задачу продолженного рана читает executeFlow
	// instanceID, registrar и listener живут весь процесс.
	instanceID string
	registrar  *runRegistrar
	listener   *net.TCPListener
}

// run проходит флоу и, пока включён repeat, повторяет его после каждого успешного рана. Единственный
// signal-контекст охватывает все циклы и межцикловое ожидание dashboard. created — ID существующих ранов,
// созданных этим процессом (продолженный при старте ран и уже удалённые в него не входят): allowlist для
// очистки старых ранов. Очистка (keep_runs выполнившегося flow) идёт после создания run dir следующего цикла и
// один раз при завершении повторения после успешного цикла, остановка которого дренировала ран; при ошибке, отмене
// или остановке без дренажа раны остаются как есть.
func (l cycleLoop) run(ctx context.Context, f *flow.Flow, hooks []lifecyclehooks.RegisteredHook) (created []string, err error) {
	// Исход последнего цикла решает код выхода, как при чистой остановке (прерывание между циклами — 130), а
	// ошибка его остановки лишь не даёт выйти с 0.
	var stopErr error
	var unfinished []string // раны, чьё удаление очисткой упало на полпути
	defer func() { err = withStopError(err, stopErr, os.Stderr) }()
	opts := runOptions{
		launch:          l.launch,
		requireApproval: l.requireApproval,
		exitOnFail:      l.exitOnFail,
		worktreeDir:     l.worktreeDir,
		forceNewRun:     l.forceNewRun,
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
		// Один токен на процесс: у следующего цикла нет канала, чтобы передать новый.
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
		// executeFlow зовёт afterRun после успешного рана, до паузы dashboard: по этой ранней оценке выбирается
		// пауза (короткая между циклами или полная перед выходом). Решение о следующем цикле — ниже.
		var next cycleDecision
		opts.afterRun = func() bool {
			next = l.decideNext(ctx, f, opts.packs, hooks, opts.cycle)
			return next.continues()
		}
		res, err := executeCycle(ctx, f, cycleConfig(stagepack.MergeRecipes(l.cfg, opts.packs), f, l.cliMaxParallel), hooks, opts)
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
			// Engine forbids starting another cycle after a hard or medium limit; this is an ordinary end.
			fmt.Println("afm: repeat stopped: budget limit reached")
			if stopErr == nil {
				created, unfinished = prune(created, unfinished, f.Repeat.KeepRuns)
			}
			return created, nil
		}
		completed++
		early := next
		if next.continues() {
			// Ранняя оценка выбрала лишь длину паузы dashboard; за паузу flow.yaml мог измениться, поэтому
			// создание следующего рана решает свежее чтение перед run dir.
			next = l.decideNext(ctx, f, opts.packs, hooks, completed)
		}
		// Core держит последний результат до Ctrl+C: сигнал владельца при явно финальной ранней оценке — штатный
		// конец, а не прерывание.
		finalHold := l.launch == launchCore && (early.stopReason != "" || early.err != nil)
		switch {
		// next может быть ранней оценкой из opts.afterRun, посчитанной до паузы: Ctrl+C во время самой паузы
		// между циклами должен приводить к прерыванию, даже если next уже нёс err/stopReason до отмены.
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
			// Ран этого цикла мог не завершить свою работу: следующий цикл поверх него не начинается.
			return created, nil
		}

		keepRuns := f.Repeat.KeepRuns // правило завершившегося цикла; created не включает новый ран
		opts.onRunCreated = func(string) { created, unfinished = prune(created, unfinished, keepRuns) }
		f, hooks, opts.packs, opts.packChanges = next.flow, next.hooks, next.packs, nil
		opts.forceNewRun = true // продолжать можно только ран первого входа процесса
		opts.previousRunID = res.RunID
		opts.task = res.Task
		fmt.Printf("afm: starting cycle %d\n", completed+1)
	}
}

// cycleDecision — что делать после успешного цикла. Нулевое значение (отмена по Ctrl+C) — не продолжать и не
// сообщать причину: run вернёт ошибку прерывания.
type cycleDecision struct {
	flow  *flow.Flow
	hooks []lifecyclehooks.RegisteredHook
	packs stagepack.Resolved
	// stopReason — повторение закончено без ошибки (достигнут max_cycles или repeat выключен).
	stopReason string
	// err — flow.yaml невалиден или правка требует перезапуска afm run.
	err error
}

func (d cycleDecision) continues() bool { return d.flow != nil }

// decideNext решает судьбу цикла после done успешных. Достигнутый max_cycles текущего flow flow.yaml не
// читает; иначе файл перечитывается до создания run dir следующего цикла.
func (l cycleLoop) decideNext(ctx context.Context, f *flow.Flow, packs stagepack.Resolved, hooks []lifecyclehooks.RegisteredHook, done int) cycleDecision {
	if !repeatContinues(f.Repeat, done) {
		return cycleDecision{stopReason: fmt.Sprintf("max_cycles %d reached", f.Repeat.MaxCycles)}
	}
	if ctx.Err() != nil {
		return cycleDecision{}
	}
	return l.reload(f, packs, hooks, done)
}

// repeatContinues сообщает, нужен ли ещё один цикл после completed успешных.
func repeatContinues(r flow.RepeatConfig, completed int) bool {
	return r.Enabled && (r.MaxCycles == 0 || completed < r.MaxCycles)
}

// cycleConfig накладывает max_parallel флоу на копию базовой конфигурации: CLI > flow > config. База не
// меняется, поэтому удалённый из flow.yaml max_parallel возвращает значение конфигурации.
func cycleConfig(base config.Config, f *flow.Flow, cliMaxParallel bool) config.Config {
	if !cliMaxParallel && f.MaxParallel > 0 {
		base.Executor.MaxParallel = f.MaxParallel
	}
	return base
}

// reload перечитывает flow.yaml перед циклом completed+1. Непустой stopReason — повторение закончено без
// ошибки (repeat выключен или достигнут новый max_cycles); ошибка — flow.yaml невалиден или правка требует
// перезапуска afm run. Всё это происходит до создания run dir.
func (l cycleLoop) reload(prev *flow.Flow, prevPacks stagepack.Resolved, prevHooks []lifecyclehooks.RegisteredHook, completed int) cycleDecision {
	fail := func(cause error) cycleDecision {
		return cycleDecision{err: fmt.Errorf("cycle %d not started (%d completed): %w", completed+1, completed, cause)}
	}
	next, packs, err := l.readFlow()
	if err != nil {
		return fail(fmt.Errorf("parse flow: %w", err))
	}
	cfg := stagepack.MergeRecipes(l.cfg, packs)
	if err := config.ValidateVerifySpecs(next, cfg); err != nil {
		return fail(fmt.Errorf("verify: %w", err))
	}
	switch {
	case !next.Repeat.Enabled:
		return cycleDecision{stopReason: fmt.Sprintf("repeat is disabled in %s", cmp.Or(l.flowPath, "the pipeline flow"))}
	case !repeatContinues(next.Repeat, completed):
		return cycleDecision{stopReason: fmt.Sprintf("max_cycles %d reached", next.Repeat.MaxCycles)}
	}
	// Each flow counts with the recipes of its own packs, so every cycle matches what the container started with.
	if err := l.checkReloadCompatible(prev, next, stagepack.MergeRecipes(l.cfg, prevPacks), cfg); err != nil {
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
	// A reloaded flow keeps the launch's --no-worktree, or every reload would look like a worktree change.
	if err == nil && f != nil && l.noWorktree {
		disableWorktrees(f)
	}
	return f, packs, err
}

// checkReloadCompatible отклоняет правки, меняющие worktree или Docker-монтирование: их создаёт
// `afm run` один раз до первого цикла. prevCfg и nextCfg — конфигурации, с которыми идут эти флоу.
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

// checkContainerReload: контейнер монтирует проект и команды агентов один раз, поэтому root_dir вне проекта и
// другая Docker-проекция (команды, recipes, Codex-state) требуют нового контейнера.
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
	// The saved tasks of this run were prepared at start; only what the flows themselves need is compared.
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

// checkSkillLibrariesChecked: a new cycle reads the declared libraries. Whether a path leads to the same library
// here as on the host can only be judged on the host, so a library the host did not check at re-exec needs a
// restart, which runs that check again.
func (l cycleLoop) checkSkillLibrariesChecked(next *flow.Flow, cfg config.Config, project string) error {
	base, err := engine.EffectiveRoot(project, l.worktreeDir, next)
	if err != nil {
		return err
	}
	return engine.CheckedByHost(engine.SkillLibraryDirs(engine.PlannedSkillRun(next, cfg, base, nil)))
}

// takeContainerTransport один раз читает одноразовый transport хоста — env-секреты хуков и дескриптор
// browser — и удаляет его из окружения процесса. Дальше циклы пользуются сохранёнными значениями.
func takeContainerTransport(hooks []lifecyclehooks.RegisteredHook) (*browser.Descriptor, error) {
	if err := engine.ResolveLifecycleEnv(absRootDir(), hooks); err != nil {
		return nil, err
	}
	desc := descriptorFromEnv()
	// Strip consumed hook and browser transport from afm's env: the engine no longer touches the process env,
	// and afm's own children (dashboard git, contracts gitcmd) must not inherit the secrets.
	lifecyclehooks.UnsetTransportVars()
	browser.UnsetTransportVars()
	return desc, nil
}

// carryHookEnv переносит разрешённый env хуков из прошлого flow в перечитанный. В контейнере transport уже
// удалён, поэтому состав хуков с env (ID, слой, спецификация, порядок) должен совпасть; остальные поля хука
// берутся из нового flow.yaml.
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
