package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/contracts/worktree"
	"github.com/akopichin/afm/pkg/mcpserver"
	"github.com/akopichin/afm/pkg/runregistry"
	"github.com/akopichin/afm/pkg/runreport"
	"github.com/akopichin/afm/pkg/server"
	"github.com/akopichin/afm/pkg/stagepack"
)

// runOptions carries per-invocation choices into executeFlow.
type runOptions struct {
	requireApproval bool
	exitOnFail      bool
	launch          launchMode
	worktreeDir     string           // "" = agents run in the main checkout
	forceNewRun     bool             // set by the clear flags: never resume
	resumeRun       *engine.SavedRun // the only run the engine may resume, as this start read it; nil = any
	runName         string           // run directory prefix; f.Name when --worktree was not given
	// cycle — номер прохода с 1; метаданные repeat публикуются только при f.Repeat.Enabled. previousRunID —
	// ран предыдущего цикла. afterRun вызывается после успешного рана, до паузы dashboard, и оценивает, последует
	// ли ещё цикл: тогда dashboard держится недолго. Оценка выбирает лишь паузу; цикл стартует по свежему чтению.
	cycle         int
	previousRunID string
	afterRun      func() (moreCycles bool)
	// onRunCreated вызывается сразу после создания (или открытия) run dir, до запуска стадий.
	onRunCreated func(runID string)
	flowPath     string // файл флоу, в который «Save to flow.yaml» записывает лимит; "" — сохранение недоступно
	// packs — флоу этого прохода с развёрнутыми пакетами стадий: его копия ложится в каталог рана. packChanges —
	// изменения пакетов продолженного рана: их печатают и пишут в ленту, когда движок открыл именно этот ран.
	packs       stagepack.Resolved
	packChanges []stagepack.Change
	// pipeline — binding рана к снимку пакета; nil без --pipeline.
	pipeline *pipelineBinder
	// containerBrowser — дескриптор browser из transport, прочитанный один раз за процесс (только в контейнере).
	containerBrowser *browser.Descriptor
	mcp              mcpSettings
	// task дописывается к prompt флоу и сохраняется в каталоге каждого рана; пусто — ран берёт задачу из своего
	// task.md, если он продолжает прежний.
	task string
	// instanceID отличает этот процесс по /api/runtime; registrar — его запись в реестре (nil без неё).
	instanceID string
	registrar  *runRegistrar
	// listener — заранее открытый сокет API (--listen-any-port), на котором служит каждый цикл; nil — порт из конфигурации.
	listener *net.TCPListener
	// ownerToken выдаёт токен владельца, один на процесс; nil — маршруты владельца закрыты.
	ownerToken func() string
}

// runDeps are the steps of `afm run` a test replaces to stop the command at a known point.
type runDeps struct {
	preparePipeline func(ctx context.Context, pf pipelineFlags, base config.Config, worktreeName string, clearWorktree, clearForce, forceNew bool) (*pipelinePlan, error)
	readFlow        func(ctx context.Context, path string, opts stagepack.Options) (*flow.Flow, stagepack.Resolved, error)
}

func newRunCmd() *cobra.Command {
	return newRunCmdWith(runDeps{preparePipeline: preparePipelineRun, readFlow: readFlow})
}

func newRunCmdWith(deps runDeps) *cobra.Command {
	var limits limitFlags
	var idleTimeout time.Duration
	var port int
	var modeFlag string
	var requireApproval bool
	var exitOnFail bool
	var worktreeClear bool
	var worktreeClearForce bool
	var worktreeName string
	var noWorktree bool
	var mcpFlag bool
	var mcpOff bool
	var mcpAllow string
	var taskFlag string
	var instanceIDFlag string
	var launchID string
	var listenAnyPort bool
	var flowLaunch string
	var prepared preparedRun
	var pf pipelineFlags

	cmd := &cobra.Command{
		Use:   "run [flow.yaml]",
		Short: "Run a flow (or resume the latest run)",
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() { err = withRerunCommand(err, cmd, args) }()
			// One stop request for the whole command, its preparation and every repeat cycle: SIGTERM (docker stop,
			// a supervisor, a CI cancel) stops like Ctrl+C, and every cleanup deferred below still runs.
			ctx, stop := signal.NotifyContext(commandContext(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			// Before any config, cache or run is touched: a contradictory command line must leave nothing behind.
			if err := pf.validate(args); err != nil {
				return err
			}
			if flowLaunch != "" && (pf.active() || !config.ReExecedIntoContainer()) {
				return errors.New("--flow-launch is internal: only the container side of a Docker run of a flow file accepts it")
			}
			isPrepared := cmd.Flags().Changed("prepared-run")
			if isPrepared && !config.ReExecedIntoContainer() {
				return errors.New("--prepared-run is internal: only the container side of a Docker run accepts it")
			}
			// The host names the instance of every container it starts. One started by hand has no host that prepared it.
			isFromHost := config.ReExecedIntoContainer() && instanceIDFlag != ""
			resolvedExitOnFail, err := resolveExitOnFail(exitOnFail, cmd.Flags().Changed("exit-on-fail"), os.Getenv("AFM_EXIT_ON_FAIL"))
			if err != nil {
				return err
			}
			home, _ := os.UserHomeDir()
			cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
			if err != nil {
				return err
			}
			limits.isTotalSet = cmd.Flags().Changed("max-parallel-total")
			if err := limits.apply(&cfg.Executor); err != nil {
				return err
			}
			if idleTimeout > 0 {
				cfg.Executor.IdleTimeout = idleTimeout
			}
			if cmd.Flags().Changed("port") {
				cfg.Server.Port = &port
			}
			if listenAnyPort && cmd.Flags().Changed("port") {
				return errors.New("--listen-any-port cannot be combined with --port")
			}
			instanceID := instanceIDFlag
			if instanceID == "" {
				instanceID = runregistry.NewInstanceID()
			} else if !runregistry.ValidInstanceID(instanceID) {
				return errors.New("--instance-id must be 32 lowercase hex characters")
			}
			if launchID != "" {
				// A host-started run has nobody at the terminal: a tab would open on every launch.
				noBrowser := false
				cfg.Server.OpenBrowser = &noBrowser
			}
			// Opened once the command line is accepted: the port is known before the run is prepared and
			// reaches the API server as is.
			var apiListener *net.TCPListener
			if listenAnyPort {
				ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					return fmt.Errorf("--listen-any-port: %w", err)
				}
				defer ln.Close() //nolint:errcheck
				tcpAddr, ok := ln.Addr().(*net.TCPAddr)
				if !ok {
					return fmt.Errorf("--listen-any-port: unexpected address %v", ln.Addr())
				}
				realPort := tcpAddr.Port
				cfg.Server.Port = &realPort
				apiListener = ln
			}
			// Before the flow, worktree, Docker re-exec or the run itself: a refused mode must create nothing.
			launch, err := parseLaunchMode(modeFlag)
			if err != nil {
				return err
			}
			if err := launch.validate(cfg); err != nil {
				return err
			}
			mcp, err := parseMCPSettings(mcpFlags{
				on:       mcpFlag,
				off:      mcpOff,
				allowSet: cmd.Flags().Changed("mcp-allow"),
				allow:    mcpAllow,
			}, cfg)
			if err != nil {
				return err
			}
			// Before the flow, worktree or Docker re-exec: a refused task must create nothing.
			var task string
			if cmd.Flags().Changed("task") {
				if task, err = loadTask(ctx, taskFlag, cmd.InOrStdin()); err != nil {
					return preparationError(ctx, err)
				}
			}

			// Before the pipeline or worktree is prepared, so a process that dies there is still discoverable.
			var registrar *runRegistrar
			if cfg.Server.GetPort() > 0 && !config.ReExecedIntoContainer() {
				registrar = openRegistrar(launch, cfg, mcp, instanceID, launchID)
				defer registrar.Close()
			}

			// Before the pipeline or flow is read: a contradictory request must create nothing.
			if noWorktree && worktreeName != "" {
				return errors.New("--no-worktree and --worktree cannot be used together")
			}

			var flowPath string
			var flowData []byte
			if !pf.active() {
				if flowPath, err = resolveFlowPath(args); err != nil {
					return err
				}
				if flowLaunch == "" {
					// Read once: a pipe such as /dev/stdin has nothing left for a second preparation.
					if flowData, err = os.ReadFile(flowPath); err != nil {
						return preparationError(ctx, fmt.Errorf("parse flow: read flow file: %w", err))
					}
				}
			}
			prepareAndRun := func(cfg config.Config) error {
				var err error
				held := heldRuns{}
				var f *flow.Flow
				var plan *pipelinePlan
				var packs stagepack.Resolved
				if pf.active() {
					// The package's flow and agents are assembled in memory; no config file is read for them or written.
					if plan, err = deps.preparePipeline(ctx, pf, cfg, worktreeName, worktreeClear, worktreeClearForce, task != ""); err != nil {
						return preparationError(ctx, err)
					}
					f, cfg, packs = plan.setup.loaded.Flow, plan.setup.cfg, plan.setup.loaded.packs
					announcePipeline(plan)
				} else {
					opts := stagepack.Options{Data: flowData}
					switch {
					case flowLaunch != "":
						// The container runs the flow as the host expanded it: no pack is resolved here.
						if opts.Handed, err = readLaunchRecord(flowLaunch); err != nil {
							return err
						}
					case worktreeClear || worktreeClearForce || task != "":
						// A clear flag or a task starts a new run.
					default:
						// A run that recorded its stage packs is continued on them.
						opts.Continue = continuedRun(worktreeName, held)
					}
					if f, packs, err = deps.readFlow(ctx, flowPath, opts); err != nil {
						return preparationError(ctx, fmt.Errorf("parse flow: %w", err))
					}
				}
				// The cycles get the configuration without the packs' recipes and add those of their own flow's packs.
				loopCfg := cfg
				cfg = stagepack.MergeConfig(cfg, packs)

				if noWorktree {
					disableWorktrees(f)
				}

				// Fail fast before anything is created — the name becomes part of a run directory even when
				// worktrees themselves end up unused in-container (resolveWorktree's ReExecedIntoContainer
				// branch never reaches worktree.PlanFor to validate it there).
				if worktreeName != "" {
					if err := worktree.ValidateName(worktreeName); err != nil {
						return err
					}
				}

				mode, err := clearModeFromFlags(worktreeClear, worktreeClearForce)
				if err != nil {
					return err
				}
				forceNew := mode != worktree.ClearNone || task != "" || plan != nil && plan.forceNew
				choice := chooseRun(nil, f, packs, held)
				if !forceNew {
					saved, err := engine.SavedRunFor(mode, runsDir(), runNameFor(worktreeName, f.Name), f)
					switch {
					case err == nil:
						choice = chooseRun(saved, f, packs, held)
					case cfg.Docker.IsDockerEnabled():
						return err
					default:
						// Without Docker the engine itself decides about a run it cannot read.
						choice.isFinal = false
					}
				}
				switch {
				case isPrepared:
					if choice, err = choice.asPrepared(prepared, f); err != nil {
						return err
					}
				case choice.isFinal && isFromHost:
					return errors.New("the flow or the run to continue has got templates since the host prepared the container; nothing was started, run the command again")
				default:
					// The host and a container started by hand choose themselves; without templates the engine does.
				}
				// The flow, its packs and its pipeline are read before the run is chosen, for the run there was to continue then.
				readFor := packs.ContinuedRun()
				if plan != nil && plan.resume != nil {
					readFor = plan.resume.RunID
				}
				if err := choice.checkReadFor(readFor, packs); err != nil {
					return err
				}
				if err := config.ValidateVerifySpecs(choice.flow, cfg); err != nil {
					return fmt.Errorf("verify: %w", err)
				}
				// Combine before re-exec: host and container must use identical secret indices.
				hooks := combineRunHooks(cfg, choice.flow)
				wtDir, wtLock, err := resolveWorktree(ctx, absRootDir(), f, cfg, mode, worktreeName)
				if err != nil {
					return preparationError(ctx, err) // resolveWorktree's own errors already carry a "worktree: " prefix
				}
				registrar.SetProject(runNameFor(worktreeName, f.Name), wtDir)
				// Held for the entire run, a container's included (docker.ReExec blocks on it), so a concurrent
				// --worktree-clear always sees it. Only the host has a lock: resolveWorktree returns nil in the container.
				if wtLock != nil {
					defer wtLock.Close() //nolint:errcheck
				}
				// In Docker mode the host process re-execs into the container, which re-runs RunE and
				// reaches this point a second time (resolveWorktree's ReExecedIntoContainer branch just
				// reads the transport env) — skip the print there so it isn't shown twice.
				if wtDir != "" && !config.ReExecedIntoContainer() {
					fmt.Printf("afm: worktree %s (branch %s)\n", wtDir, runNameFor(worktreeName, f.Name))
				}

				// The host has already told it before the Docker re-exec.
				if !config.ReExecedIntoContainer() {
					warnTokens(os.Stderr, packs)
				}

				// Skills are synced only on the host (see syncSkillsForRun), so this must run before the Docker re-exec.
				syncSkillsForRun(home, os.Stderr)
				// Looked for before the Docker re-exec: the container gets them with the expanded flow and reaches no pack
				// source. They are reported once the engine opened the continued run.
				packChanges := packChangesOf(ctx, packs, plan)

				if cfg.Docker.IsDockerEnabled() {
					releaseOwnerTokenForDocker(os.Stdout)
					var handed []byte
					// The container is prepared for the templates read here: an edit of the file made since must not reach it.
					if packs.HasPacks() || choice.isFinal {
						if handed, err = stagepack.HandOver(packs, packChanges); err != nil {
							return err
						}
					}
					var launchArgs []string
					switch {
					case plan != nil:
						launchPath, err := writePipelineLaunch(plan, handed)
						if err != nil {
							return err
						}
						defer os.Remove(launchPath) //nolint:errcheck
						launchArgs = []string{"--pipeline-launch=" + launchPath}
					case handed != nil:
						launchPath, err := writeLaunchRecord(handed)
						if err != nil {
							return err
						}
						defer os.Remove(launchPath) //nolint:errcheck
						launchArgs = []string{"--flow-launch=" + launchPath}
					default:
						// A flow without stage packs and templates: the container reads it as written.
					}
					if task != "" {
						// The container reads the task from a file: the text must not appear in docker's argv.
						taskPath, err := writeTaskSnapshot(absRootDir(), task)
						if err != nil {
							return err
						}
						defer os.Remove(taskPath) //nolint:errcheck
						launchArgs = append(launchArgs, "--task=@"+taskPath)
					}
					if choice.isFinal {
						launchArgs = append(launchArgs, "--prepared-run="+choice.saved.RunID(), fmt.Sprintf("--prepared-own-templates=%t", choice.saved.HasOwnTemplates()))
					}
					launchArgs = append(launchArgs, "--instance-id="+instanceID)
					containerStarted := func() bool { return false }
					if port := cfg.Server.GetPort(); port > 0 {
						// Docker publishes the port itself: release it, and keep the container on the same one.
						if apiListener != nil {
							_ = apiListener.Close()
						}
						launchArgs = append(launchArgs, fmt.Sprintf("--port=%d", port), "--listen-any-port=false")
						containerStarted = watchContainer(registrar, port)
					}
					// The flags above go before a "--" of the host's arguments, which would make them positional.
					hostArgs, positionals := splitAtDash(cmd, withAbsoluteFlowArg(cmd, os.Args[1:]))
					return reexecFlow(ctx, absRootDir(), f, choice, cfg, hooks, wtDir, launch, hostArgs, containerStarted, append(launchArgs, positionals...)...)
				}

				// reasoning is never a hard error — warn on non-canonical/cursor values and proceed. Emitted
				// after the Docker re-exec branch so it prints exactly once: on a Docker run the in-container
				// afm reaches this point, not the host (which returned above).
				for _, w := range cfg.ReasoningWarnings() {
					fmt.Fprintf(os.Stderr, "warning: %s\n", w)
				}

				if err := preparationError(ctx, ctx.Err()); err != nil {
					return err
				}
				loop := cycleLoop{
					flowPath:        flowPath,
					packs:           packs,
					packChanges:     packChanges,
					cfg:             loopCfg,
					limits:          limits,
					launch:          launch,
					worktreeName:    worktreeName,
					noWorktree:      noWorktree,
					worktreeDir:     wtDir,
					requireApproval: requireApproval,
					exitOnFail:      resolvedExitOnFail,
					forceNewRun:     forceNew || choice.isFinal && choice.saved == nil,
					mcp:             mcp,
					task:            task,
					instanceID:      instanceID,
					registrar:       registrar,
					listener:        apiListener,
				}
				if choice.isFinal {
					loop.resumeRun = choice.saved
				}
				if plan != nil {
					loop.binder = newPipelineBinder(plan.setup, plan.runName, worktreeName, plan.resume)
					loop.loadFlow = func() (*flow.Flow, stagepack.Resolved, error) { return reloadPipelineFlow(plan.setup.loaded) }
				}
				_, err = loop.run(ctx, choice.flow, hooks)
				return err
			}
			err = prepareAndRun(cfg)
			if errors.Is(err, engine.ErrRunChanged) && !isFromHost {
				// Nothing exists yet: prepare again, for the run there is to continue now. The host's container cannot.
				err = prepareAndRun(cfg)
			}
			if errors.Is(err, engine.ErrRunChanged) {
				return fmt.Errorf("%w; nothing was started, run the command again", err)
			}
			return err
		},
	}
	cmd.Flags().IntVar(&limits.maxParallel, "max-parallel", 0, "max parallel stages per agent command (env: AFM_MAX_PARALLEL; 0=not set here)")
	cmd.Flags().IntVar(&limits.total, "max-parallel-total", 0, "max stages working at once in the whole run, whatever their command; 0 lifts a limit set elsewhere (env: AFM_MAX_PARALLEL_TOTAL)")
	cmd.Flags().DurationVar(&idleTimeout, "idle-timeout", 0, "agent idle timeout")
	cmd.Flags().IntVar(&port, "port", 0, "dashboard port (0=use config)")
	cmd.Flags().StringVar(&modeFlag, "mode", "", "launch mode: dashboard (HTTP API and Web UI, default) or core (HTTP API only)")
	cmd.Flags().BoolVar(&mcpFlag, "mcp", false, "serve MCP on /mcp of the HTTP API (default whenever the API runs); needs a port")
	cmd.Flags().BoolVar(&mcpOff, "mcp-off", false, "do not serve MCP")
	cmd.Flags().StringVar(&mcpAllow, "mcp-allow", "", "MCP permissions, comma-separated: reply,stages,approve,budget, or read for read-only (default: all groups)")
	cmd.Flags().StringVar(&instanceIDFlag, "instance-id", "", "internal: process id a host expects in /api/runtime")
	cmd.Flags().StringVar(&launchID, "launch-id", "", "internal: launch id of a host-started run")
	cmd.Flags().BoolVar(&listenAnyPort, "listen-any-port", false, "internal: serve the HTTP API on a free loopback port")
	_ = cmd.Flags().MarkHidden("instance-id")
	_ = cmd.Flags().MarkHidden("launch-id")
	_ = cmd.Flags().MarkHidden("listen-any-port")
	cmd.Flags().StringVar(&taskFlag, "task", "", "initial task appended to the flow prompt: text, @file, @- (stdin) or an http(s) URL; starts a new run")
	cmd.Flags().BoolVar(&requireApproval, "require-approval", false, "fail if a stage plan needs approval but no dashboard is running")
	cmd.Flags().BoolVar(&exitOnFail, "exit-on-fail", false, "stop the run and exit 1 when a stage fails (env: AFM_EXIT_ON_FAIL)")
	cmd.Flags().BoolVar(&worktreeClear, "worktree-clear", false, "recreate the flow worktree, discarding uncommitted changes but keeping its branch and commits; also starts a fresh run")
	cmd.Flags().BoolVar(&worktreeClearForce, "worktree-clear-force", false, "recreate the flow worktree AND its branch from HEAD, discarding the branch's commits; also starts a fresh run")
	cmd.Flags().StringVar(&pf.source, "pipeline", "", "run a pipeline package from a local directory or Git (<repo>[//<subdir>][@<ref>]) instead of a flow file")
	cmd.Flags().StringVar(&pf.options, "pipeline-options", "", "options file (docker.agents and collaboration.profiles) layered over the pipeline package; requires --pipeline")
	cmd.Flags().StringVar(&pf.launch, "pipeline-launch", "", "internal: launch record handed to the container")
	_ = cmd.Flags().MarkHidden("pipeline-launch")
	cmd.Flags().StringVar(&flowLaunch, "flow-launch", "", "internal: the flow the host expanded, handed to the container")
	_ = cmd.Flags().MarkHidden("flow-launch")
	cmd.Flags().StringVar(&prepared.id, "prepared-run", "", "internal: the run the host prepared the container for, empty for a new one")
	cmd.Flags().BoolVar(&prepared.hasOwnTemplates, "prepared-own-templates", false, "internal: that run had saved its templates by then")
	_ = cmd.Flags().MarkHidden("prepared-run")
	_ = cmd.Flags().MarkHidden("prepared-own-templates")
	cmd.Flags().BoolVar(&noWorktree, "no-worktree", false, "run in the checkout itself even if the flow or config enables worktrees; cannot be combined with --worktree")
	cmd.Flags().StringVar(&worktreeName, "worktree", "", "worktree/branch name (default: flow name); implies worktrees are enabled and isolates this run under .afm/runs/<name>-…")
	return cmd
}

func resolveExitOnFail(flagValue, flagSet bool, env string) (bool, error) {
	if flagSet {
		return flagValue, nil
	}
	enabled, known := parseEnvBool(env)
	if !known {
		return false, errors.New("AFM_EXIT_ON_FAIL must be 1/true/yes/on or 0/false/no/off")
	}
	return enabled, nil
}

// runBrowser hands the engine the managed browser: in the container the manager runs on the host and the
// descriptor was rebuilt from transport env once per process (takeContainerTransport); natively we own the
// manager for the run's lifetime.
func (o runOptions) runBrowser(ctx context.Context, cfg config.Config) (*browser.Descriptor, func(), error) {
	if config.ReExecedIntoContainer() {
		return o.containerBrowser, func() {}, nil
	}
	desc, cleanup, err := startBrowser(ctx, cfg, browser.BrowserModeNative)
	return desc, cleanup, err
}

// enginePaths turns the process-wide roots into the explicit paths the engine works with.
func enginePaths(worktreeDir string) engine.Paths {
	exe, _ := os.Executable()
	return engine.Paths{
		AfmRoot:     absRootDir(),
		AfmDir:      absPath(fmDir()),
		RunsDir:     absPath(runsDir()),
		WorktreeDir: worktreeDir,
		Executable:  exe,
	}
}

// executeFlow runs one pass of the flow under the caller's signal context. The engine owns the run
// resources; this function only composes the transports around it, in the order the run needs:
// workspace, Open, dashboard, Start, Wait, hold, then stopRun: Shutdown, dashboard shutdown, Close. The error is
// the pass's own; the stop's error is in the result, since the exit code is decided by the caller that knows
// whether the owner interrupted between cycles.
func executeFlow(ctx context.Context, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, opts runOptions) (result cycleResult, err error) {
	humanControl := cfg.Server.GetPort() > 0
	ws := openWorkspace(humanControl)
	var files engine.FileResolver
	if ws != nil {
		// Deferred before the stop below, so it runs after it: the run reads files through ws until it is closed.
		defer ws.Close() //nolint:errcheck
		files = engine.FileResolver{Resolve: workspaceResolveFile(ws), CurrentSHA: workspaceCurrentFileSHA(ws)}
	}
	// The task joins the prompt of this pass only: the engine reads Prompt after OnRunCreated, and the caller's
	// flow stays as the user wrote it.
	passFlow := *f
	var task string
	// The callback cannot fail Open; the engine asks for the browser next, before it saves the run's definitions, and its
	// error there leaves the run without them.
	var runCreatedErr error
	onRunCreated := func(runID string) {
		if opts.pipeline != nil {
			runCreatedErr = opts.pipeline.runCreated(runID, opts.cycle)
		}
		runDir := filepath.Join(absPath(runsDir()), runID)
		if runCreatedErr == nil {
			if runCreatedErr = stagepack.Record(runDir, opts.packs, opts.packChanges); runCreatedErr == nil {
				warnPackChanges(runID, opts.packChanges)
			}
		}
		var err error
		if task, err = prepareRunTask(runDir, opts.task); err != nil && runCreatedErr == nil {
			runCreatedErr = err
		}
		passFlow.Prompt = promptWithTask(f.Prompt, task)
		opts.registrar.SetRun(runID)
		if opts.onRunCreated != nil {
			opts.onRunCreated(runID)
		}
	}
	engineOpts := engine.Options{
		Paths:     enginePaths(opts.worktreeDir),
		RunName:   opts.runName,
		ForceNew:  opts.forceNewRun,
		ResumeRun: opts.resumeRun,
		// f, hooks and packs are prepared for the run as it was then; without templates the engine still picks the run itself.
		MatchTemplates: true,
		Policies: engine.Policies{
			HumanControl:       humanControl,
			RequireApproval:    opts.requireApproval,
			ExitOnFail:         opts.exitOnFail,
			AssistantAvailable: humanControl,
		},
		Cycle:        engine.Cycle{Number: opts.cycle, PreviousRunID: opts.previousRunID},
		OnRunCreated: onRunCreated,
		Browser: func() (*browser.Descriptor, func(), error) {
			if runCreatedErr != nil {
				return nil, func() {}, runCreatedErr
			}
			return opts.runBrowser(ctx, cfg)
		},
		Files:  files,
		Debug:  debugEnabled,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	// Assigned only when set: a nil *budgetExporter in the interface would look like a configured exporter.
	exporter := budgetExporterFor(opts.flowPath, f, opts.packs)
	if exporter != nil {
		engineOpts.BudgetExporter = exporter
	}
	run, err := engine.Open(ctx, engine.Spec{Flow: &passFlow, Config: cfg.Execution(), Hooks: hooks}, engineOpts)
	if err != nil {
		return cycleResult{}, err
	}
	var srv *server.Server
	// Every way out from here drains the run while the dashboard is still up, then stops the dashboard, which
	// reads the stores until then, and closes the run last.
	defer func() { result.StopErr = stopRun(ctx, run, serverOf(srv), runStopPeriods, os.Stderr) }()
	if runCreatedErr != nil {
		return cycleResult{}, runCreatedErr
	}

	read := run.Read()
	// The report masks task titles with the hooks' secrets; a plain flow file is the only place that declares them.
	if err := runreport.WriteHookRefs(read.RunDir(), hooks); err != nil {
		fmt.Fprintf(os.Stderr, "warning: hook references not recorded, afm report will not mask their secrets: %v\n", err)
	}
	collab := run.CollaborationSetup()
	serverCfg := server.Config{
		RunDir:      read.RunDir(),
		Runtime:     server.RuntimeInfo{Mode: opts.launch.String(), InstanceID: opts.instanceID, Ready: run.Ready},
		Description: f.Description,
		// The dashboard reads stage config from the runtime registry on every call, not a map frozen
		// at startup.
		Stages:            registryStageProvider{reader: read, profiles: profileRegistry(collab)},
		Store:             read,
		UIBus:             read.Events(),
		RedactSecrets:     read.RedactSecrets,
		ReviewState:       read.ReviewState,
		Actions:           run.Stages(),
		Secondary:         run.Stages(),
		Workspace:         ws,
		Accounting:        run.CostProvider(cfg.Accounting.IsEnabled()),
		UsageAnalytics:    run.UsageAnalytics(),
		SideAgent:         run.Assistant(),
		CollaborationMode: run.Capabilities().Mode,
		Budgets:           run.Budgets(),
	}
	wireCollaboration(&serverCfg, run.Capabilities(), run.Collaboration(), run.StageDiscussion)
	if exporter != nil {
		serverCfg.BudgetExport = exporter
	}
	if run.Capabilities().ConditionalApproval {
		serverCfg.Approval = run.Stages()
	}
	if opts.ownerToken != nil {
		serverCfg.OwnerToken = opts.ownerToken()
	}
	// Assigned only when enabled: a nil *Service in the interface would look like a mounted MCP endpoint.
	if opts.mcp.enabled {
		svc, err := mcpserver.New(mcpserver.Config{
			RunDir:        serverCfg.RunDir,
			Reader:        read,
			Events:        read.Events(),
			Stages:        serverCfg.Stages,
			Commands:      run.Stages(),
			Approval:      serverCfg.Approval,
			Budgets:       run.Budgets(),
			Cost:          serverCfg.Accounting,
			ShowMoney:     cfg.Accounting.ShowMoneyEnabled(),
			RedactSecrets: read.RedactSecrets,
			Groups:        opts.mcp.groups,
			Version:       version,
		})
		if err != nil {
			return cycleResult{}, fmt.Errorf("mcp: %w", err)
		}
		serverCfg.MCP = svc
	}
	wireRunActions(&serverCfg, cfg, run.Mesh(), run.Graph(), run.Flow())
	srv, agentAPIURL, err := startServerOn(cfg, serverCfg, opts.launch, opts.cycle <= 1, opts.listener)
	if err != nil {
		return cycleResult{}, err
	}
	if srv != nil {
		opts.registrar.SetEndpoint(loopbackURL(agentAPIURL))
	}

	if err := run.Start(ctx, engine.Endpoints{AgentAPIURL: agentAPIURL}); err != nil {
		return cycleResult{}, err
	}
	opts.registrar.SetReady(true)
	// The run is cancelled through ctx given to Start; Wait itself must outlive that cancellation to report
	// the interrupted run's error.
	res, _ := run.Wait(context.WithoutCancel(ctx))
	if res.Err != nil {
		return cycleResult{RunID: res.RunID, Resumed: res.Resumed}, runExitError(ctx, res.Err, res.RunDir)
	}
	// Err is nil for a run with a failed stage too; success is the persisted finished state with all done.
	out := cycleResult{RunID: res.RunID, Resumed: res.Resumed, Completed: res.Completed, Budget: res.Budget, Task: task}
	if res.Budget != nil && res.Budget.Held {
		return out, budgetHeldExit(ctx, run, opts.flowPath, opts.pipeline != nil)
	}
	if out.Completed || !f.Repeat.Enabled {
		fmt.Printf("afm: flow %q completed\n", f.Name)
	} else {
		fmt.Printf("afm: flow %q: cycle %d did not complete successfully\n", f.Name, opts.cycle)
	}
	// The next cycle estimate is needed before the dashboard hold, to choose its length.
	moreCycles := out.Completed && res.Budget == nil && opts.afterRun != nil && opts.afterRun()
	if srv != nil {
		holdAfterResult(ctx, srv, opts.launch, moreCycles)
	}
	return out, nil
}

// holdAfterResult keeps the server up after a successful run so a client can read the final state. Dashboard
// waits a grace for the UI; core has no UI to wait for, so its last hold ends only when the owner interrupts.
func holdAfterResult(ctx context.Context, srv *server.Server, launch launchMode, moreCycles bool) {
	switch {
	case moreCycles:
		// The next cycle serves on the same port: no need to wait for a tab.
		label := modeDashboard
		if launch == launchCore {
			label = "api"
		}
		fmt.Printf("  %s: holding %s before the next cycle\n", label, interCycleDrainGrace)
		waitForDashboardGrace(ctx, interCycleDrainGrace)
	case launch == launchCore:
		fmt.Println("  api: holding the final state until interrupted (Ctrl+C)")
		<-ctx.Done()
	default:
		fmt.Printf("  dashboard: holding at least %s for UI to render final state\n", dashboardExitGraceMinimum)
		drainDashboard(ctx, srv.ConnectedClients)
	}
}

func resolveFlowPath(args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	entries, err := os.ReadDir(flowsDir())
	if err != nil {
		return "", errors.New("no flow file provided and " + flowsDir() + "/ not found")
	}
	var yamls []string
	for _, e := range entries {
		if !e.IsDir() && (filepath.Ext(e.Name()) == extYAML || filepath.Ext(e.Name()) == extYML) {
			yamls = append(yamls, filepath.Join(flowsDir(), e.Name()))
		}
	}
	if len(yamls) == 0 {
		return "", errors.New("no flow YAML files found in " + flowsDir() + "/")
	}
	if len(yamls) == 1 {
		return yamls[0], nil
	}
	return "", fmt.Errorf("multiple flow files found; specify one: %v", yamls)
}

// budgetExporterFor is nil without a flow file, which leaves saving to the flow unavailable. A typed nil must
// not reach the engine's interface.
func budgetExporterFor(flowPath string, f *flow.Flow, packs stagepack.Resolved) *budgetExporter {
	if flowPath == "" {
		return nil
	}
	return newBudgetExporter(flowPath, absRootDir(), f, packs)
}

// budgetHeldExit reports the scopes that keep a run without a dashboard from finishing. Nobody can raise a limit
// there, so the process ends with the hold code; a restarted run reads the flow again and continues by itself.
func budgetHeldExit(ctx context.Context, run *engine.Run, flowPath string, packaged bool) error {
	views, err := run.Budgets().List(context.WithoutCancel(ctx))
	if err != nil {
		fmt.Fprintf(os.Stderr, "afm: cannot list the held budgets: %v\n", err)
	}
	fmt.Println("afm: the run is held by a budget limit")
	for _, v := range views {
		if v.Hold != nil {
			fmt.Printf("  %s: %s · %s\n", budgetLabel(v), budgetFigures(v), budgetState(v))
		}
	}
	if packaged {
		// The flow lives in an immutable package snapshot: there is no file to edit here.
		fmt.Println("afm: the limit is part of the pipeline package; run with a dashboard port to raise it and continue")
		return &host.ExitError{Code: budgetHeldExitCode, Silent: true}
	}
	file := "the flow file"
	if flowPath != "" {
		file = relativeToRoot(absRootDir(), flowPath)
	}
	fmt.Printf("afm: raise the limit in %s; a restarted run continues by itself, or run with a dashboard port to edit and continue\n", file)
	return &host.ExitError{Code: budgetHeldExitCode, Silent: true}
}
