package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/spf13/cobra"
)

var rootDir string
var debugEnabled bool

// The flag wins over the environment variable; without both the root is the current directory.
const (
	rootDirFlag = "dir"
	rootDirEnv  = "AFM_DIR"
)

// Вшивается при сборке через -ldflags "-X main.version=…".
var version = "dev"

// Абсолютный: пути из afm-root уходят агентам, чей CWD может быть worktree.
func absRootDir() string {
	return absPath(rootDir)
}

// Keeps the path as is when the working directory is unreadable.
func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func fmDir() string {
	return filepath.Join(rootDir, config.AfmDir)
}

func runsDir() string {
	return filepath.Join(fmDir(), "runs")
}

func flowsDir() string {
	return filepath.Join(fmDir(), "flows")
}

// dirFlag пуст, если флаг не задан.
func resolveRootDir(dirFlag, envDir string) string {
	switch {
	case dirFlag != "":
		return dirFlag
	case envDir != "":
		return envDir
	default:
		return "."
	}
}

func resolveDebug(flag bool, env string) bool {
	if flag {
		return true
	}
	enabled, _ := parseEnvBool(env)
	return enabled
}

// Пустое значение выключено; known=false для неизвестного.
func parseEnvBool(env string) (enabled, known bool) {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "1", "true", yesString, "on":
		return true, true
	case "", "0", "false", noString, "off":
		return false, true
	default:
		return false, false
	}
}

func main() {
	// A copy of afm started as an agent's process group anchor does nothing else.
	if host.Bootstrap(os.Args) {
		return
	}
	os.Exit(runMain(os.Args[1:]))
}

// Без os.Exit, чтобы код завершения можно было проверить в тестах.
func runMain(args []string) int {
	root := newRootCmd()
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	var subprocessErr *docker.SubprocessExitError
	if errors.As(err, &subprocessErr) {
		return subprocessErr.Code
	}

	var exitErr *host.ExitError
	if errors.As(err, &exitErr) {
		if !exitErr.Silent {
			cmd.PrintErrln(cmd.ErrPrefix(), err.Error())
		}
		return exitErr.Code
	}

	cmd.PrintErrln(cmd.ErrPrefix(), err.Error())
	// Send usage to stderr: stdout belongs to the browser MCP's JSON-RPC transport.
	cmd.PrintErrln(cmd.UsageString())
	return 1
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "afm",
		Short:         "Orchestrate multi-stage AI flows",
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			rootDir = resolveRootDir(rootDir, os.Getenv(rootDirEnv))
			debugEnabled = resolveDebug(debugEnabled, os.Getenv("AFM_DEBUG"))
			if debugEnabled {
				// чтобы re-exec внутри Docker тоже логировал
				_ = os.Setenv("AFM_DEBUG", "1")
			}
			return nil
		},
	}
	root.Version = version
	root.PersistentFlags().StringVar(&rootDir, rootDirFlag, "", "base directory for .afm (default: current dir, env: AFM_DIR)")
	root.PersistentFlags().BoolVar(&debugEnabled, "debug", false, "log exact agent input (prompt) to <run>/debug.log and per-stage <phase>.prompt.log (env: AFM_DEBUG)")
	root.AddCommand(
		newRunCmd(),
		newCheckCmd(),
		newReportCmd(),
		newApproveCmd(),
		newReviseCmd(),
		newRetryCmd(),
		newInitCmd(),
		newValidateCmd(),
		newPipelinesCmd(),
		newListCmd(),
		newInstallSkillsCmd(),
		newMemoryCmd(),
		host.NewBrowserCommand(),
		host.NewAgentCommand(),
		host.NewStageCommand(),
		newMCPCmd(),
		newServeCmd(),
		host.NewSchemaCmd(),
		host.NewStopHookCmd(),
	)
	return root
}
