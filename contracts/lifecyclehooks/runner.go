package lifecyclehooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/akopichin/afm/contracts/redact"
	"github.com/akopichin/afm/contracts/transportenv"
)

// DefaultHookTimeout применяется, когда h.Timeout == 0. 30s: уведомлящие
// скрипты короткие; 5 минут (как у script-стадий) — слишком щедро для observer.
const DefaultHookTimeout = 30 * time.Second

// hookRetryBackoff — пауза между попытками одного delivery.
const hookRetryBackoff = time.Second

// buildEnv формирует окружение hook-процесса: InheritEnv==false → minimalBaseEnv; InheritEnv==true →
// stripTransportVars.
func buildEnv(h Hook, cfg DispatcherConfig, p Payload) []string {
	base := cfg.BaseEnv
	if base == nil {
		base = os.Environ()
	}
	var env []string
	if h.InheritEnv {
		env = stripTransportVars(slices.Clone(base)) // полное наследование, но без transport-переменных (codex #2)
	} else {
		env = minimalBaseEnv(base) // spec-дефолт: минимальное окружение (whitelist — transport не тащится)
	}
	env = append(env, afmVars(cfg, p)...) // AFM_*
	for k, v := range h.ResolvedEnv {
		env = append(env, k+"="+v) // резолвнутые секреты — последними (перекрывают)
	}
	return env
}

// afmVars — скалярные AFM_* переменные события/рана. Для flow-событий
// стадийные переменные пустые (контракт спеки).
func afmVars(cfg DispatcherConfig, p Payload) []string {
	var env []string
	stage := p.Stage
	set := func(k, v string) { env = append(env, k+"="+v) }
	set("AFM_HOOK_EVENT", string(p.Event))
	set("AFM_HOOK_EVENT_ID", p.EventID)
	set("AFM_FLOW_NAME", p.Flow.Name)
	set("AFM_RUN_ID", p.Flow.RunID)
	set("AFM_RUN_DIR", absEnvPath(p.Flow.RunDir))
	set("AFM_ROOT_DIR", absEnvPath(p.Flow.RootDir))
	if p.Flow.Cycle > 0 { // вне repeat переменной нет; унаследованную убирает stripTransportVars
		set("AFM_FLOW_CYCLE", strconv.Itoa(p.Flow.Cycle))
	}
	if stage != nil {
		set("AFM_STAGE_ID", stage.ID)
		set("AFM_STAGE_NAME", stage.Name)
		set("AFM_STAGE_FROM", stage.From)
		set("AFM_STAGE_TO", stage.To)
	} else {
		set("AFM_STAGE_ID", "")
		set("AFM_STAGE_NAME", "")
		set("AFM_STAGE_FROM", "")
		set("AFM_STAGE_TO", "")
	}
	return env
}

// absEnvPath абсолютизирует путь ТОЛЬКО на границе процесса — в окружении hook-команды (cmd.Dir afm не
// меняет, значит относительный RunDir/RootDir внутри afm резолвится стабильно и сам по себе не ломается;
// проблема ровно там, где путь пересекает границу процесса, см. AGENTS.md/dev-plan.md D4). JSON payload на
// stdin (Flow.RunDir/RootDir) намеренно не трогаем — у него отдельный контракт схемы. Пустая строка (легитимно
// означает "не задано") остаётся пустой — filepath.Abs("") вернул бы CWD, что было бы сменой семантики.
func absEnvPath(p string) string {
	if p == "" {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// minimalBaseEnv — spec-дефолт окружения hook-процесса: whitelist PATH/HOME/ locale/TMPDIR/proxy/certs из base.
func minimalBaseEnv(base []string) []string {
	keys := []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR"}
	var out []string
	for _, k := range keys {
		if v, ok := lookupEnv(base, k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// lookupEnv is the value of key in env; the last entry wins, as in a process environment.
func lookupEnv(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// stripTransportVars убирает внутренние transport-переменные из унаследованного
// окружения (codex #2): секреты хуков/agent-shim не должны течь в hook-процесс.
// AFM_FLOW_CYCLE тоже снимается: его задаёт только afmVars, чужой цикл (вложенный afm run) не должен просочиться.
func stripTransportVars(env []string) []string {
	out := env[:0]
	for _, kv := range env {
		if transportenv.Is(kv) || strings.HasPrefix(kv, "AFM_FLOW_CYCLE=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// runCommand выполняет команду хука: sh -c, stdin = JSON-payload, CWD = cfg.RootDir, stdout/stderr
// дописываются в logPath. Попытки: h.Retries+1, каждая ограничена timeout.
func runCommand(ctx context.Context, h Hook, cfg DispatcherConfig, p Payload, logPath string) error {
	attempts := h.Retries + 1
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		lastErr = execOne(ctx, h, cfg, p, logPath, attempt)
		if lastErr == nil {
			return nil
		}
		if attempt < attempts {
			select {
			case <-time.After(hookRetryBackoff):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return lastErr
}

func execOne(ctx context.Context, h Hook, cfg DispatcherConfig, p Payload, logPath string, attempt int) error {
	timeout := h.Timeout
	if timeout == 0 {
		timeout = DefaultHookTimeout
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	payloadJSON, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	shell, shellErr := hookShell(cfg)
	cmd := exec.CommandContext(attemptCtx, shell, "-c", h.Command)
	cmd.Dir = cfg.RootDir
	cmd.Stdin = bytes.NewReader(payloadJSON)
	cmd.Env = buildEnv(h, cfg, p)
	if cfg.ChildEnv != nil {
		cmd.Env = cfg.ChildEnv(cmd.Env)
	}
	// Своя process group: таймаут-килл бьёт по группе, иначе внук скрипта держал бы stdout-канал и Run висел
	// до его конца — тот же урок, что pkg/executor.killProcessGroup.
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		killProcessGroup(cmd, syscall.SIGKILL)
		return nil
	}

	// Потоковая запись stdout/stderr прямо в лог-файл: буфер в памяти не ограничен, шумный хук за
	// 30s-таймаута мог бы исчерпать память и уронить afm — observer не должен иметь такой рычаг.
	logFile, logErr := openAttemptLog(logPath)
	var sink io.Writer = logFile
	var redactor *redact.Writer
	if logErr == nil {
		if vals := secretValues(h); len(vals) > 0 {
			redactor = redact.NewWriter(logFile, vals)
			sink = redactor
		}
		// Заголовок пишем через sink, а не напрямую в logFile: сами поля заголовка — не секреты, но
		// defense-in-depth — не должно быть ни одной строки лога хука, обходящей редактор, если он активен.
		_, _ = fmt.Fprintf(sink, "=== %s event=%s id=%s stage=%s attempt=%d ===\n",
			time.Now().Format(time.RFC3339), p.Event, p.EventID, stageIDOrDash(p), attempt)
		cmd.Stdout = sink
		cmd.Stderr = sink
	} else {
		log.Printf("WARN: lifecycle hook log %s: %v", logPath, logErr)
	}
	err = shellErr // a failed search for sh fails the attempt as a failed run does, in the log too
	if err == nil {
		err = cmd.Run()
	}
	if logErr == nil {
		// Best-effort финальная строка: диск мог отвалиться посреди попытки. Идёт через sink (редактор при
		// наличии секретов) — err может нести секрет из stderr агента.
		_, _ = fmt.Fprintf(sink, "=== attempt %d finished: %v ===\n", attempt, err)
		if redactor != nil {
			redactor.Close() // флаш буферизованного хвоста в logFile
		}
		logFile.Close()
	}
	// Санитизировать ошибку ДО возврата (она уходит в OnError → notices.jsonl).
	if err != nil {
		err = errors.New(redact.String(err.Error(), secretValues(h)))
	}
	return err
}

// hookShell is the sh a hook runs in: found by cfg.LookPath when set, else left to exec's search on this
// process's PATH.
func hookShell(cfg DispatcherConfig) (string, error) {
	const shell = "sh"
	if cfg.LookPath == nil {
		return shell, nil
	}
	return cfg.LookPath(shell)
}

// openAttemptLog создаёт/дописывает лог хука. Один воркер на хук → записи сериализованы, мьютекс не нужен.
func openAttemptLog(logPath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

func stageIDOrDash(p Payload) string {
	if p.Stage != nil && p.Stage.ID != "" {
		return p.Stage.ID
	}
	return "-"
}
