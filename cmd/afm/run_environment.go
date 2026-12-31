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

// Core has no page, so a tab would only point at a 404.
func opensHostBrowser(cfg config.Config, launch launchMode) bool {
	return launch == launchDashboard && cfg.Server.GetPort() > 0 && cfg.Server.IsOpenBrowser()
}

// The container starts in the project root, not in the host's working directory.
func withAbsoluteFlowArg(cmd *cobra.Command, args []string) []string {
	i, _ := positionalIndex(cmd, args)
	if i < 0 {
		return args
	}
	return slices.Concat(args[:i:i], []string{absPath(args[i])}, args[i+1:])
}

// Flags afm adds go before "--", where cobra still reads them as flags.
func splitAtDash(cmd *cobra.Command, args []string) (flags, tail []string) {
	if _, dash := positionalIndex(cmd, args); dash >= 0 {
		return args[:dash:dash], args[dash:]
	}
	return args, nil
}

// Walked as cobra does; -1 means none.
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
			// "--flag=value" or attached short flags carry their value.
		case names > 0:
			names--
		case first >= 0:
		default:
			first = i
		}
	}
	return first, -1
}

// 0 for an unknown flag or a switch.
func flagValueCount(f *pflag.Flag) int {
	if f == nil || f.NoOptDefVal != "" {
		return 0
	}
	return 1
}

// A stop before the container starts ends the command with cleanups; a later one is forwarded to the container.
func reexecFlow(ctx context.Context, afmRoot string, f *flow.Flow, choice runChoice, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, worktreeDir string, launch launchMode, hostArgs []string, containerStarted func() bool, extraArgs ...string) error {
	rc, err := dockerRunConfig(afmRoot, f, choice, cfg, hooks, worktreeDir, hostArgs, extraArgs)
	if err != nil {
		return preparationError(ctx, err)
	}
	// Start now: the manager must be serving while `docker run` blocks.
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

	// Started after the last step that can fail, so a refused or stopped run opens no tab.
	if err := preparationError(ctx, ctx.Err()); err != nil {
		return err
	}
	if opensHostBrowser(cfg, launch) {
		hostBrowserOpener(rc.DashboardPort)
	}
	return reexecWithRetry(ctx, rc, containerStarted)
}

// afm inside may need runstop.Interrupted to drain; Docker's default 10 s would kill it.
const containerStopTimeout = runstop.Interrupted + 10*time.Second

// A resumed run adds frozen skill libraries and unfinished helper commands. extraArgs win over hostArgs.
func dockerRunConfig(afmRoot string, f *flow.Flow, choice runChoice, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, worktreeDir string, hostArgs, extraArgs []string) (docker.ReExecConfig, error) {
	absDir, err := filepath.Abs(afmRoot)
	if err != nil {
		return docker.ReExecConfig{}, fmt.Errorf("resolve project dir: %w", err)
	}
	if err := docker.CheckClaudeDockerAuth(cfg.Client.Command); err != nil {
		return docker.ReExecConfig{}, err
	}
	proj, err := engine.ProjectDocker(choice.flow, cfg, engine.ResumeTaskCommands(choice.saved, choice.flow, cfg))
	if err != nil {
		return docker.ReExecConfig{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return docker.ReExecConfig{}, fmt.Errorf("resolve home dir: %w", err)
	}
	// Before docker -v could create a missing source as a root-owned dir. f, not the run's: repeat starts from it.
	skillMounts, skillLibraries, err := engine.PrepareSkillMounts(absDir, worktreeDir, home, f, cfg, choice.saved)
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
	// A helper profile configured after this scan has no mount and stays unavailable until the next run.
	return docker.ReExecConfig{
		Image:         cfg.Docker.GetImage(),
		ProjectDir:    absDir,
		Commands:      docker.ScanCommandsWithExtra(choice.flow, cfg.Client.Command, proj.Generated, proj.Extra),
		DashboardPort: cfg.Server.GetPort(),
		ExtraMounts:   slices.Concat(cfg.Docker.ExtraMounts, skillMounts),
		RunArgs:       cfg.Docker.RunArgs,
		// The absolute --dir wins over a user's relative one inside Docker.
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
