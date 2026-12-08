package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// opensHostBrowser — core has no page, so a tab would only point at a 404.
func opensHostBrowser(cfg config.Config, launch launchMode) bool {
	return launch == launchDashboard && cfg.Server.GetPort() > 0 && cfg.Server.IsOpenBrowser()
}

// withAbsoluteFlowArg replaces the flow path as the user typed it (flowArg, "" when none) with its absolute path:
// the container starts in the project root, not in the host's working directory.
func withAbsoluteFlowArg(args []string, flowArg string) []string {
	i := slices.Index(args, flowArg)
	if flowArg == "" || i < 0 {
		return args
	}
	return slices.Concat(args[:i:i], []string{absPath(flowArg)}, args[i+1:])
}

// saved is the run this start would resume (nil for a new run): its frozen skill libraries need mounts too, and its
// unfinished helper tasks their commands. extraArgs follow the original arguments, so they win over a repeated flag. containerStarted tells whether the
// container already answered: a failed `docker run` is retried only before that.
func reexecFlow(afmRoot string, f *flow.Flow, cfg config.Config, hooks []lifecyclehooks.RegisteredHook, worktreeDir string, saved *engine.SavedRun, launch launchMode, flowArg string, containerStarted func() bool, extraArgs ...string) error {
	absDir, err := filepath.Abs(afmRoot)
	if err != nil {
		return fmt.Errorf("resolve project dir: %w", err)
	}
	if err := docker.CheckClaudeDockerAuth(cfg.Client.Command); err != nil {
		return err
	}
	proj, err := engine.ProjectDocker(f, cfg, engine.ResumeTaskCommands(saved, f, cfg))
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home dir: %w", err)
	}
	// Checked here, before docker -v could create a missing source as an empty root-owned directory.
	skillMounts, skillLibraries, err := engine.PrepareSkillMounts(absDir, worktreeDir, home, f, cfg, saved)
	if err != nil {
		return err
	}
	browserEnabled := cfg.Docker.FileBrowser.IsEnabled()
	var fileRoots docker.FileRootManifest
	if browserEnabled {
		fileRoots, err = docker.BuildFileRootManifest(absDir, cfg.Docker.ExtraMounts)
		if err != nil {
			return fmt.Errorf("build file root manifest: %w", err)
		}
	}
	port := cfg.Server.GetPort()
	// Managed browser capability: start the host-side manager NOW (it must be
	// serving while `docker run` blocks) and forward the transport to the container.
	_, browserDesc, browserCleanup, berr := startBrowser(cfg, browser.BrowserModeDocker)
	if berr != nil {
		return berr
	}
	defer browserCleanup()

	// A separate host process survives re-exec and opens the container dashboard; started after the last step
	// that can fail, so a refused run opens no tab.
	if opensHostBrowser(cfg, launch) {
		hostBrowserOpener(port)
	}

	// Helper profile and saved task commands are prepared for Docker alongside the stage commands: a profile
	// configured after this scan has no mount and stays unavailable until the next run.
	rc := docker.ReExecConfig{
		Image:         cfg.Docker.GetImage(),
		ProjectDir:    absDir,
		Commands:      docker.ScanCommandsWithExtra(f, cfg.Client.Command, proj.Generated, proj.Extra),
		DashboardPort: port,
		ExtraMounts:   slices.Concat(cfg.Docker.ExtraMounts, skillMounts),
		// The absolute, final --dir wins over a user's relative flag inside Docker.
		ExtraArgs:          slices.Concat(withAbsoluteFlowArg(withoutTaskArg(os.Args[1:]), flowArg), []string{"--dir=" + absDir}, extraArgs),
		ClientCommand:      cfg.Client.Command,
		Recipes:            proj.Recipes,
		SecretsFile:        cfg.Docker.SecretsFile,
		Hooks:              hooks,
		MountCodexState:    proj.MountCodexState,
		FileBrowserEnabled: browserEnabled,
		FileRoots:          fileRoots,
		WorktreeDir:        worktreeDir,
		SkillLibraries:     skillLibraries,
	}
	if browserDesc != nil {
		rc.BrowserEnabled = true
		rc.BrowserToken = browserDesc.Token
		rc.BrowserEndpoint = browserDesc.Endpoint
		rc.BrowserEpoch = browserDesc.Epoch
		rc.BrowserAppURL = browserDesc.AppURL
		rc.BrowserAppContainerPort = cfg.Browser.GetAppPort()
		rc.BrowserAppHostPort = portFromURL(browserDesc.AppURL)
	}
	return reexecWithRetry(rc, containerStarted)
}
