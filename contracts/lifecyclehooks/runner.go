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

// DefaultHookTimeout действует при h.Timeout == 0: хуки-уведомлялки короткие.
const DefaultHookTimeout = 30 * time.Second

// hookRetryBackoff: пауза между попытками одной доставки.
const hookRetryBackoff = time.Second

func buildEnv(h Hook, cfg DispatcherConfig, p Payload) []string {
	base := cfg.BaseEnv
	if base == nil {
		base = os.Environ()
	}
	var env []string
	if h.InheritEnv {
		env = stripTransportVars(slices.Clone(base)) // полное наследование, но без transport-переменных
	} else {
		env = minimalBaseEnv(base) // минимальное окружение: transport не тащится
	}
	env = append(env, afmVars(cfg, p)...)
	for k, v := range h.ResolvedEnv {
		env = append(env, k+"="+v) // секреты последними: они перекрывают
	}
	return env
}

// Для flow-событий стадийные переменные пустые.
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

// Абсолютный путь нужен только в env хука (другой cwd); пустая строка остаётся "не задано", payload не трогаем.
func absEnvPath(p string) string {
	if p == "" {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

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

// lookupEnv: the last entry wins, as in a process environment.
func lookupEnv(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// Секреты хуков и agent-shim не должны течь в hook-процесс; чужой AFM_FLOW_CYCLE вложенного afm run тоже.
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

// runCommand: sh -c, stdin = JSON, CWD = cfg.RootDir, вывод дописывается в logPath; h.Retries+1 попыток.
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
	// Kill по process group: иначе внук скрипта держит stdout-пайп и Run висит.
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		killProcessGroup(cmd, syscall.SIGKILL)
		return nil
	}

	// Вывод идёт в файл, а не в память: шумный хук не должен уронить afm.
	logFile, logErr := openAttemptLog(logPath)
	var sink io.Writer = logFile
	var redactor *redact.Writer
	if logErr == nil {
		if vals := secretValues(h); len(vals) > 0 {
			redactor = redact.NewWriter(logFile, vals)
			sink = redactor
		}
		// Заголовок тоже через sink: ни одна строка лога не должна обходить редактор.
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
		// Best-effort; через sink, потому что err может нести секрет.
		_, _ = fmt.Fprintf(sink, "=== attempt %d finished: %v ===\n", attempt, err)
		if redactor != nil {
			redactor.Close() // флаш буферизованного хвоста в logFile
		}
		logFile.Close()
	}
	// Санитизировать до возврата: ошибка уходит в OnError → notices.jsonl.
	if err != nil {
		err = errors.New(redact.String(err.Error(), secretValues(h)))
	}
	return err
}

// hookShell ищет sh через cfg.LookPath, иначе в PATH этого процесса.
func hookShell(cfg DispatcherConfig) (string, error) {
	const shell = "sh"
	if cfg.LookPath == nil {
		return shell, nil
	}
	return cfg.LookPath(shell)
}

// Один воркер на хук, поэтому записи сериализованы без мьютекса.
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
