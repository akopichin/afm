package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/internal/runstop"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// opensHostBrowser — core has no page, so a tab would only point at a 404.
func opensHostBrowser(cfg config.Config, launch launchMode) bool {
	return launch == launchDashboard && cfg.Server.GetPort() > 0 && cfg.Server.IsOpenBrowser()
}

// withAbsoluteFlowArg replaces the positional flow path of cmd's arguments with its absolute path: the container
// starts in the project root, not in the host's working directory.
func withAbsoluteFlowArg(cmd *cobra.Command, args []string) []string {
	i, _ := positionalIndex(cmd, args)
	if i < 0 {
		return args
	}
	return slices.Concat(args[:i:i], []string{absPath(args[i])}, args[i+1:])
}

// splitAtDash splits args before the "--" that ends cmd's flags, tail empty without one: flags afm adds for the
// container go between them, where cobra still reads them as flags.
func splitAtDash(cmd *cobra.Command, args []string) (flags, tail []string) {
	if _, dash := positionalIndex(cmd, args); dash >= 0 {
		return args[:dash:dash], args[dash:]
	}
	return args, nil
}

// positionalIndex is the index in args of the first positional argument and of the "--" ending the flags (-1: none),
// walked as cobra does: command names first, a flag with a value consumes the next argument, flags may follow a path.
func positionalIndex(cmd *cobra.Command, args []string) (first, dash int) {
	first = -1
	names := len(strings.Fields(cmd.CommandPath())) - 1 // the root's own name is not in args
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if first < 0 && i+1 < len(args) {
				first = i + 1
			}
			return first, i
		case strings.HasPrefix(arg, "--") && !strings.Contains(arg, "="):
			i += flagValueCount(cmd.Flags().Lookup(arg[2:]))
		case len(arg) == 2 && arg[0] == '-' && arg[1] != '-':
			i += flagValueCount(cmd.Flags().ShorthandLookup(arg[1:]))
		case strings.HasPrefix(arg, "-") && arg != "-":
			// "--flag=value" or attached short flags carry their value with them.
		case names > 0:
			names--
		case first >= 0:
			// A later positional argument.
		default:
			first = i
		}
	}
	return first, -1
}

// flagValueCount is how many arguments after the flag name the flag consumes: 0 for an unknown flag or a switch.
func flagValueCount(f *pflag.Flag) int {
	if f == nil || f.NoOptDefVal != "" {
		return 0
	}
	return 1
}

// reexecFlow runs the flow in a Docker container. afm catches the stop signal until docker.ReExec returns: a stop
// before the container starts ends the command with its cleanups, a later one docker.ReExec forwards to the container.
func reexecFlow(ctx context.Context, afmRoot string, f, runFlow *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, worktreeDir string, saved *engine.SavedRun, launch launchMode, hostArgs []string, containerStarted func() bool, extraArgs ...string) error {
	rc, err := dockerRunConfig(afmRoot, f, runFlow, cfg, hooks, worktreeDir, saved, hostArgs, extraArgs)
	if err != nil {
		return preparationError(ctx, err)
	}
	// Managed browser capability: start the host-side manager NOW (it must be
	// serving while `docker run` blocks) and forward the transport to the container.
	browserDesc, browserCleanup, err := startBrowser(ctx, cfg, browser.BrowserModeDocker)
	if err != nil {
		return preparationError(ctx, err)
	}
	defer browserCleanup()
	if browserDesc != nil {
		rc.BrowserEnabled = true
		rc.BrowserToken = browserDesc.Token
		rc.BrowserEndpoint = browserDesc.Endpoint
		rc.BrowserEpoch = browserDesc.Epoch
		rc.BrowserAppURL = browserDesc.AppURL
		rc.BrowserAppContainerPort = cfg.Browser.GetAppPort()
		rc.BrowserAppHostPort = portFromURL(browserDesc.AppURL)
	}

	// A separate host process survives re-exec and opens the container dashboard; started after the last step
	// that can fail, so a refused or stopped run opens no tab.
	if err := preparationError(ctx, ctx.Err()); err != nil {
		return err
	}
	if opensHostBrowser(cfg, launch) {
		hostBrowserOpener(rc.DashboardPort)
	}
	return reexecWithRetry(ctx, rc, containerStarted)
}

// containerStopTimeout is how long `docker stop` waits for the container: afm inside may need runstop.Interrupted
// to drain, and Docker's default 10 s would kill it midway.
const containerStopTimeout = runstop.Interrupted + 10*time.Second

// dockerRunConfig checks and prepares what `docker run` needs. runFlow is f as this run executes it (flowOfRun); saved,
// the run being resumed (nil for a new one), adds its frozen skill libraries and unfinished helper task commands.
// extraArgs win over a repeated flag of hostArgs.
func dockerRunConfig(afmRoot string, f, runFlow *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, worktreeDir string, saved *engine.SavedRun, hostArgs, extraArgs []string) (docker.ReExecConfig, error) {
	absDir, err := filepath.Abs(afmRoot)
	if err != nil {
		return docker.ReExecConfig{}, fmt.Errorf("resolve project dir: %w", err)
	}
	if err := docker.CheckClaudeDockerAuth(cfg.Client.Command); err != nil {
		return docker.ReExecConfig{}, err
	}
	proj, err := engine.ProjectDocker(runFlow, cfg, engine.ResumeTaskCommands(saved, runFlow, cfg))
	if err != nil {
		return docker.ReExecConfig{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return docker.ReExecConfig{}, fmt.Errorf("resolve home dir: %w", err)
	}
	// Checked here, before docker -v could create a missing source as an empty root-owned directory. f, not runFlow: the
	// next cycle of repeat starts from it.
	skillMounts, skillLibraries, err := engine.PrepareSkillMounts(absDir, worktreeDir, home, f, cfg, saved)
	if err != nil {
		return docker.ReExecConfig{}, err
	}
	browserEnabled := cfg.Docker.FileBrowser.IsEnabled()
	var fileRoots docker.FileRootManifest
	if browserEnabled {
		fileRoots, err = docker.BuildFileRootManifest(absDir, cfg.Docker.ExtraMounts)
		if err != nil {
			return docker.ReExecConfig{}, fmt.Errorf("build file root manifest: %w", err)
		}
	}
	// Helper profile and saved task commands are prepared for Docker alongside the stage commands: a profile
	// configured after this scan has no mount and stays unavailable until the next run.
	return docker.ReExecConfig{
		Image:         cfg.Docker.GetImage(),
		ProjectDir:    absDir,
		Commands:      docker.ScanCommandsWithExtra(runFlow, cfg.Client.Command, proj.Generated, proj.Extra),
		DashboardPort: cfg.Server.GetPort(),
		ExtraMounts:   slices.Concat(cfg.Docker.ExtraMounts, skillMounts),
		// The absolute, final --dir wins over a user's relative flag inside Docker.
		ExtraArgs:          slices.Concat(withoutTaskArg(hostArgs), []string{"--dir=" + absDir}, extraArgs),
		ClientCommand:      cfg.Client.Command,
		Recipes:            proj.Recipes,
		SecretsFile:        cfg.Docker.SecretsFile,
		Hooks:              hooks,
		MountCodexState:    proj.MountCodexState,
		FileBrowserEnabled: browserEnabled,
		FileRoots:          fileRoots,
		WorktreeDir:        worktreeDir,
		SkillLibraries:     skillLibraries,
		StopTimeout:        containerStopTimeout,
	}, nil
}
