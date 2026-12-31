package docker

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
	"github.com/akopichin/afm/contracts/secrets"
	"github.com/akopichin/afm/contracts/timezone"
)

const containerHome = "/home/afm"

// Путь worktree, подготовленного хостом: создать worktree может только хост.
const WorktreeEnvVar = "AFM_DOCKER_WORKTREE"

// Библиотеки скилов, проверенные хостом: только он видит, та же ли это библиотека, поэтому без рестарта годны они.
const SkillLibrariesEnvVar = "AFM_DOCKER_SKILL_LIBRARIES"

// CommandMount: нестандартный агент для монтирования в контейнер.
type CommandMount struct {
	HostPath      string
	ContainerName string
}

// ReExecConfig: параметры перезапуска afm в Docker.
type ReExecConfig struct {
	Image           string
	ProjectDir      string
	Commands        []CommandMount
	DashboardPort   int                // порт dashboard; при >0 пробрасывается на хост через -p
	ExtraMounts     config.ExtraMounts // доп. хост-директории (могут начинаться с ~) → монтируются :ro
	RunArgs         []string
	ExtraArgs       []string
	ClientCommand   string                        // имя агента из config (для проверки auth при command: claude)
	Recipes         map[string]config.AgentRecipe // autoShim: команды с recipe → генерируются, секрет → transient env
	SecretsFile     string                        // опц. override для default-слоёв secrets.env
	MountCodexState bool                          // монтировать ~/.codex read-only; entrypoint копирует его в $HOME/.codex

	// Сколько `docker stop` ждёт до SIGKILL (секунды вверх); 0 это срок Docker, 10 с.
	StopTimeout time.Duration

	// включён ли встроенный файловый браузер
	FileBrowserEnabled bool
	// Манифест корней; передаётся только при включённом браузере и непустых Roots.
	FileRoots FileRootManifest

	// Worktree хоста, пусто если выключен. Лежит под ProjectDir (это проверяет вызывающий), отдельный mount не нужен.
	WorktreeDir string

	// см. SkillLibrariesEnvVar
	SkillLibraries []string

	// Итоговые lifecycle-хуки, собранные вызывающим до docker-ветки.
	Hooks []lifecyclehooks.RegisteredHook

	// Managed browser: менеджер поднят на хосте до docker run, контейнер получает транспорт из env.
	BrowserEnabled  bool
	BrowserToken    string // → bare -e AFM_BROWSER_TRANSPORT_TOKEN (секрет)
	BrowserEndpoint string // host.docker.internal:<managerPort> → -e AFM_BROWSER_ENDPOINT
	BrowserEpoch    string // host-generated epoch → -e AFM_BROWSER_EPOCH
	// Host-порт выбран до docker run, чтобы app-url был известен заранее.
	BrowserAppHostPort      int
	BrowserAppContainerPort int
	BrowserAppURL           string // http://127.0.0.1:<hostPort> → -e AFM_BROWSER_APP_URL (не секрет)
}

// UsesLifecycleSecrets: есть ли у хуков Env, чтобы не грузить и не передавать лишние секреты.
func UsesLifecycleSecrets(hooks []lifecyclehooks.RegisteredHook) bool {
	for _, rh := range hooks {
		if len(rh.Hook.Env) > 0 {
			return true
		}
	}
	return false
}

// CheckClaudeDockerAuth требует auth env var для command: claude в Docker.
func CheckClaudeDockerAuth(clientCommand string) error {
	if clientCommand != config.ClaudeCommand && clientCommand != "" {
		return nil
	}
	for _, key := range config.ClaudeAuthEnvVars {
		if os.Getenv(key) != "" {
			return nil
		}
	}
	return fmt.Errorf(
		"command: claude в Docker-режиме требует auth через env var.\n" +
			"macOS Keychain (OAuth-сессия) недоступен из Linux-контейнера.\n\n" +
			"Варианты:\n" +
			"  1. Claude Pro/Max: сгенерировать долгоживущий токен:\n" +
			"       claude setup-token\n" +
			"     и добавить в ~/.zshrc:\n" +
			"       export CLAUDE_CODE_OAUTH_TOKEN=sk-ant-si-...\n\n" +
			"  2. API-ключ Anthropic:\n" +
			"       export ANTHROPIC_API_KEY=sk-ant-api-<ключ>",
	)
}

// SubprocessExitError вместо os.Exit: вызывающий выходит с err.Code.
type SubprocessExitError struct {
	Code int
}

func (e *SubprocessExitError) Error() string {
	return fmt.Sprintf("exit: %d", e.Code)
}

var defaultExecFunc = func(argv0 string, argv []string, envv []string) error {
	c := exec.Command(argv0, argv[1:]...) //nolint:gosec
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Env = envv

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	if err := c.Start(); err != nil {
		return err
	}

	waitErr := make(chan error, 1)
	go func() { waitErr <- c.Wait() }()

	var err error
	select {
	case sig := <-sigCh:
		_ = c.Process.Signal(sig)
		err = <-waitErr
	case err = <-waitErr:
	}

	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &SubprocessExitError{Code: exitErr.ExitCode()}
		}
		return err
	}
	return &SubprocessExitError{Code: 0}
}

var execFunc = defaultExecFunc

// SetExecFunc заменяет функцию exec.
func SetExecFunc(f func(string, []string, []string) error) {
	execFunc = f
}

// ResetExecFunc возвращает дефолт (для тестов).
func ResetExecFunc() {
	execFunc = defaultExecFunc
}

// ScanCommands: нестандартные агенты flow для монтирования; не найденные в PATH молча пропускаются.
func ScanCommands(f *flow.Flow, globalCmd string, generated map[string]bool) []CommandMount {
	return ScanCommandsWithExtra(f, globalCmd, generated, nil)
}

// ScanCommandsWithExtra adds commands outside the flow, such as helper profiles, under the same rules.
func ScanCommandsWithExtra(f *flow.Flow, globalCmd string, generated map[string]bool, extra []string) []CommandMount {
	addCmd, mounts := newCommandMountCollector(generated)
	for _, cmd := range CommandNames(f, globalCmd, extra) {
		addCmd(cmd)
	}
	return mounts()
}

// CommandNames: имена агентов, искомых на хосте; отсортированы. Сравнивать имена, а не mount'ы:
// в контейнере хостовых бинарников нет в PATH.
func CommandNames(f *flow.Flow, globalCmd string, extra []string) []string {
	names := map[string]bool{globalCmd: true}
	if f != nil {
		for _, s := range f.Definitions() {
			names[s.Command] = true
			for _, cmd := range stageVerifyCommands(s) {
				names[cmd] = true
			}
		}
	}
	for _, cmd := range extra {
		names[cmd] = true
	}
	delete(names, "")
	delete(names, config.ClaudeCommand)
	return slices.Sorted(maps.Keys(names))
}

// addCmd dedups and silently skips binaries not found in PATH.
func newCommandMountCollector(generated map[string]bool) (addCmd func(cmd string), mounts func() []CommandMount) {
	seen := make(map[string]bool)
	var collected []CommandMount

	addCmd = func(cmd string) {
		if cmd == "" || cmd == config.ClaudeCommand || generated[cmd] || seen[cmd] {
			return
		}
		seen[cmd] = true
		hostPath, err := exec.LookPath(cmd)
		if err != nil {
			return
		}
		collected = append(collected, CommandMount{
			HostPath:      hostPath,
			ContainerName: filepath.Base(cmd),
		})
	}
	mounts = func() []CommandMount { return collected }
	return addCmd, mounts
}

func stageVerifyCommands(s flow.Stage) []string {
	return s.VerifyAgentCommands()
}

// UsedRecipeCommands returns recipe keys used by stages, verify, the client command or extra; only these get wrappers.
func UsedRecipeCommands(f *flow.Flow, globalCmd string, recipes map[string]config.AgentRecipe, extra ...string) map[string]bool {
	used := map[string]bool{}
	check := func(cmd string) {
		if cmd == "" || cmd == config.ClaudeCommand {
			return
		}
		if _, ok := recipes[cmd]; ok {
			used[cmd] = true
		}
	}
	check(globalCmd)
	if f != nil {
		for _, s := range f.Definitions() {
			check(s.Command)
			for _, cmd := range stageVerifyCommands(s) {
				check(cmd)
			}
		}
	}
	for _, cmd := range extra {
		check(cmd)
	}
	return used
}

// UsedRecipes keeps referenced recipes only: ReExec fails on any missing secret and would leak unused ones.
func UsedRecipes(f *flow.Flow, globalCmd string, all map[string]config.AgentRecipe, extra ...string) map[string]config.AgentRecipe {
	used := UsedRecipeCommands(f, globalCmd, all, extra...)
	out := make(map[string]config.AgentRecipe, len(used))
	for cmd := range used {
		out[cmd] = all[cmd]
	}
	return out
}

const codexAdapterCommand = "codex-as-claude"

// UsesCodex gates mounting host OAuth state; usedRecipes must hold only referenced recipes.
func UsesCodex(f *flow.Flow, globalCmd string, usedRecipes map[string]config.AgentRecipe) bool {
	if globalCmd == codexAdapterCommand {
		return true
	}
	if f != nil {
		for _, s := range f.Definitions() {
			if s.Command == codexAdapterCommand {
				return true
			}
			for _, cmd := range stageVerifyCommands(s) {
				if cmd == codexAdapterCommand {
					return true
				}
			}
		}
	}
	for _, r := range usedRecipes {
		if r.Type == config.RecipeTypeCodex {
			return true
		}
	}
	return false
}

// ReExec запускает docker run и ждёт его конца; код контейнера приходит как SubprocessExitError.
func ReExec(cfg ReExecConfig) error {
	dockerBin, err := exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("docker not found in PATH: %w", err)
	}

	home, _ := os.UserHomeDir()
	if home == "" {
		return errors.New("cannot determine home directory for Docker mounts")
	}

	// --init: tini as PID 1 reaps orphaned agent processes and forwards signals and the exit code.
	// RunArgs go first: Docker takes the last value of a repeated flag, which must be afm's.
	args := slices.Concat([]string{"docker", "run"}, cfg.RunArgs, []string{"--rm", "--init"})
	if cfg.StopTimeout > 0 {
		args = append(args, fmt.Sprintf("--stop-timeout=%d", (cfg.StopTimeout+time.Second-1)/time.Second))
	}

	if isTTY() {
		args = append(args, "-it")
	}

	// без проброса порта UI недоступен вне контейнера
	if cfg.DashboardPort > 0 {
		bind := fmt.Sprintf("127.0.0.1:%d:%d", cfg.DashboardPort, cfg.DashboardPort)
		args = append(args, "-p", bind)
	}

	// тот же абсолютный путь, чтобы os.Args прошли без изменений
	args = append(args,
		"-v", cfg.ProjectDir+":"+cfg.ProjectDir,
		"-v", home+"/.claude:"+containerHome+"/.claude",
		"-v", home+"/.afm:"+containerHome+"/.afm",
		"-w", cfg.ProjectDir,
	)
	// ~/.claude.json не монтируем: "config not found" нефатален

	for _, m := range cfg.Commands {
		args = append(args, "-v", m.HostPath+":/usr/local/bin/"+m.ContainerName+":ro")
	}

	for _, m := range cfg.ExtraMounts {
		hostPath := ResolveMountPath(cfg.ProjectDir, m.Path, home)
		containerPath := ResolveMountPath(cfg.ProjectDir, m.Path, containerHome)
		args = append(args, "-v", hostPath+":"+containerPath+":ro")
	}

	// codex: read-only во временный путь, entrypoint копирует в $HOME/.codex, чтобы обновлять auth.json не трогая хост.
	if cfg.MountCodexState {
		codexHostDir := filepath.Join(home, ".codex")
		if info, statErr := os.Stat(codexHostDir); statErr == nil && info.IsDir() {
			args = append(args, "-v", codexHostDir+":/tmp/host-codex:ro")
		}
	}

	// под non-root claude разрешает --dangerously-skip-permissions без IS_SANDBOX
	args = append(args,
		"-e", "AFM_IN_DOCKER=1",
		"-e", "AFM_HOST_UID="+strconv.Itoa(os.Getuid()),
		"-e", "AFM_HOST_GID="+strconv.Itoa(os.Getgid()),
	)
	// зона контейнера обычно UTC, а dashboard показывает время хоста
	hostTZ := timezone.Host()
	args = append(args,
		"-e", timezone.EnvHostTimeZone+"="+hostTZ.Name,
		"-e", timezone.EnvHostUTCOffsetMinutes+"="+strconv.Itoa(hostTZ.OffsetMinutes),
	)
	// без IANA-имени передаём правила зоны, чтобы DST учитывался после запуска
	if hostTZ.Name == "" {
		if zoneFile := timezone.HostZoneFile(); zoneFile != "" {
			args = append(args,
				"-v", zoneFile+":"+timezone.ContainerZoneFile+":ro",
				"-e", timezone.EnvHostZoneFile+"="+timezone.ContainerZoneFile,
			)
		}
	}
	// Только явно заданные на хосте: config резолвится заново в контейнере, и придуманный env развёл бы их.
	for _, name := range []string{"AFM_DEBUG", "AFM_ACCOUNTING", "AFM_SIDEAGENT", "AFM_COLLABORATION", "AFM_ADD_STAGE", "AFM_HIDE_ATTACH_HELPERS", "AFM_MAX_PARALLEL", "AFM_MAX_PARALLEL_TOTAL", "NO_COLOR"} {
		if value := os.Getenv(name); value != "" {
			args = append(args, "-e", name+"="+value)
		}
	}
	if value, set := os.LookupEnv("AFM_EXIT_ON_FAIL"); set {
		args = append(args, "-e", "AFM_EXIT_ON_FAIL="+value)
	}
	if cfg.FileBrowserEnabled && len(cfg.FileRoots.Roots) > 0 {
		if enc, encErr := EncodeFileRootManifest(cfg.FileRoots); encErr == nil {
			args = append(args, "-e", FileRootsEnvVar+"="+enc)
		}
	}
	// чтобы контейнер не повторял git-работу хоста
	if cfg.WorktreeDir != "" {
		args = append(args, "-e", WorktreeEnvVar+"="+cfg.WorktreeDir)
	}
	if len(cfg.SkillLibraries) > 0 {
		args = append(args, "-e", SkillLibrariesEnvVar+"="+strings.Join(cfg.SkillLibraries, string(os.PathListSeparator)))
	}
	// секреты только bare `-e KEY`: docker сам возьмёт значение из окружения
	dockerForwardEnvVars := append([]string{"ANTHROPIC_BASE_URL"}, config.ClaudeAuthEnvVars...)
	for _, key := range dockerForwardEnvVars {
		if os.Getenv(key) != "" {
			args = append(args, "-e", key)
		}
	}

	// recipe с autoShim не монтируются, секрет идёт transient env
	if len(cfg.Recipes) > 0 {
		loadedSecrets, err := LoadSecretLayers(cfg.SecretsFile, cfg.ProjectDir)
		if err != nil {
			return err
		}
		for cmd, recipe := range cfg.Recipes {
			// только codex допускает пустой Auth
			if recipe.Type == config.RecipeTypeCodex && recipe.Auth.From == "" {
				continue
			}
			val, vErr := secrets.ResolveRef(recipe.Auth.From, loadedSecrets)
			if vErr != nil {
				return fmt.Errorf("agent %s: %w", cmd, vErr)
			}
			secretVar := config.SecretEnvVar(cmd)
			_ = os.Setenv(secretVar, val) // дальше exec docker, в argv не утечёт
			args = append(args, "-e", secretVar)
			if recipe.SystemPrompt != "" {
				// system_prompt опционален: при ошибке резолва claude идёт со стандартным
				if sp, spErr := ResolveSystemPrompt(recipe.SystemPrompt); spErr == nil && sp != "" {
					sysVar := config.SyspromptEnvVar(cmd)
					_ = os.Setenv(sysVar, sp)
					args = append(args, "-e", sysVar)
				}
			}
		}
	}

	// секреты хуков резолвятся на хосте, файлы в контейнер не монтируются
	if UsesLifecycleSecrets(cfg.Hooks) {
		loadedSecrets, err := LoadSecretLayers(cfg.SecretsFile, cfg.ProjectDir)
		if err != nil {
			return err
		}
		for hookIdx, rh := range cfg.Hooks {
			if len(rh.Hook.Env) == 0 {
				continue
			}
			for varIdx, varName := range lifecyclehooks.SortedEnvKeys(rh.Hook) {
				val, rErr := secrets.ResolveRef(string(rh.Hook.Env[varName]), loadedSecrets)
				if rErr != nil {
					return fmt.Errorf("lifecycle hook %q env %q: %w", rh.Hook.ID, varName, rErr)
				}
				name := lifecyclehooks.TransportName(hookIdx, varIdx)
				_ = os.Setenv(name, val) // дальше exec docker, в argv не утечёт
				args = append(args, "-e", name)
			}
		}
	}

	// менеджер уже слушает на хосте
	if cfg.BrowserEnabled {
		if cfg.BrowserAppHostPort > 0 && cfg.BrowserAppContainerPort > 0 {
			args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:%d", cfg.BrowserAppHostPort, cfg.BrowserAppContainerPort))
		}
		_ = os.Setenv("AFM_BROWSER_TRANSPORT_TOKEN", cfg.BrowserToken) // дальше exec docker, в argv не утечёт
		args = append(args, "-e", "AFM_BROWSER_TRANSPORT_TOKEN")
		if cfg.BrowserEndpoint != "" {
			args = append(args, "-e", "AFM_BROWSER_ENDPOINT="+cfg.BrowserEndpoint)
		}
		if cfg.BrowserEpoch != "" {
			args = append(args, "-e", "AFM_BROWSER_EPOCH="+cfg.BrowserEpoch)
		}
		if cfg.BrowserAppURL != "" {
			args = append(args, "-e", "AFM_BROWSER_APP_URL="+cfg.BrowserAppURL)
		}
	}

	args = append(args, cfg.Image)
	args = append(args, cfg.ExtraArgs...)

	return execFunc(dockerBin, args, os.Environ())
}

// `-it` только при настоящем терминале
func isTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func expandHome(p, home string) string {
	return secrets.ExpandHome(p, home)
}

// ExtraMountContainerPaths: та же резолюция, что ReExec использует для -v.
func ExtraMountContainerPaths(projectContainerPath string, mounts config.ExtraMounts) []string {
	paths := make([]string, 0, len(mounts))
	for _, m := range mounts {
		paths = append(paths, ResolveMountPath(projectContainerPath, m.Path, containerHome))
	}
	return paths
}

// ResolveMountPath: "~" от home, абсолютный как есть, относительный от projectRoot.
func ResolveMountPath(projectRoot, path, home string) string {
	if strings.HasPrefix(path, "~") {
		return expandHome(path, home)
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(projectRoot, path)
	}
	return path
}
