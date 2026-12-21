package lifecyclehooks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/redact"
)

func hasEnvKey(env []string, key string) bool {
	for _, kv := range env {
		if kv == key || strings.HasPrefix(kv, key+"=") {
			return true
		}
	}
	return false
}

func hasEnv(env []string, key, val string) bool {
	for _, kv := range env {
		if kv == key+"="+val {
			return true
		}
	}
	return false
}

func TestBuildEnv_Modes(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	t.Setenv("UNRELATED_KEY", "leak-me")
	t.Setenv("AFM_HOOK_SECRET_0_0", "transport-secret") // должен вырезаться при inherit
	cfg := DispatcherConfig{RunID: "r"}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")

	// spec-дефолт: без inherit_env → минимальное окружение (UNRELATED НЕ виден)
	e1 := buildEnv(Hook{ID: "h"}, cfg, p)
	if hasEnvKey(e1, "UNRELATED_KEY") {
		t.Fatal("default must be minimal env (no ambient leakage)")
	}
	if !hasEnvKey(e1, "PATH") || !hasEnv(e1, "AFM_HOOK_EVENT", "flow_started") {
		t.Fatalf("minimal must include PATH + AFM_*: %v", e1)
	}
	// с Env → минимальное + резолвнутый секрет
	e2 := buildEnv(Hook{ID: "h", Env: map[string]SecretRef{"T": "env:X"}, ResolvedEnv: map[string]string{"T": "secret"}}, cfg, p)
	if hasEnvKey(e2, "UNRELATED_KEY") || !hasEnv(e2, "T", "secret") {
		t.Fatalf("env-hook: minimal + resolved: %v", e2)
	}
	// inherit_env: true → наследование + resolved, но БЕЗ transport-переменных
	e3 := buildEnv(Hook{ID: "h", InheritEnv: true, Env: map[string]SecretRef{"T": "env:X"}, ResolvedEnv: map[string]string{"T": "secret"}}, cfg, p)
	if !hasEnv(e3, "UNRELATED_KEY", "leak-me") || !hasEnv(e3, "T", "secret") {
		t.Fatal("inherit_env:true must inherit AND include resolved")
	}
	if hasEnvKey(e3, "AFM_HOOK_SECRET_0_0") {
		t.Fatal("inherit_env:true must still strip transport vars (codex #2)")
	}
}

func TestRunCommand_RedactsSecretInLog(t *testing.T) {
	dir := t.TempDir()
	h := Hook{ID: "h", Command: "printf 'my token is s3cr3t\\n'", Timeout: 5 * time.Second,
		Env: map[string]SecretRef{"T": "env:X"}, ResolvedEnv: map[string]string{"T": "s3cr3t"}}
	cfg := DispatcherConfig{RunID: "r", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted, Time: time.Now()}, "id")
	logPath := filepath.Join(dir, "h.log")
	if err := runCommand(context.Background(), h, cfg, p, logPath); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(logPath)
	if strings.Contains(string(raw), "s3cr3t") {
		t.Fatalf("secret leaked into log: %s", raw)
	}
	if !strings.Contains(string(raw), redact.DefaultMarker) {
		t.Fatalf("expected redaction: %s", raw)
	}
}

func TestRunCommand_HeaderRoutedThroughRedactor(t *testing.T) {
	dir := t.TempDir()
	h := Hook{ID: "h", Command: "true", Timeout: 5 * time.Second,
		Env: map[string]SecretRef{"T": "env:X"}, ResolvedEnv: map[string]string{"T": "s3cr3t-stage"}}
	cfg := DispatcherConfig{RunID: "r", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventStageFailed, StageID: "s3cr3t-stage", Time: time.Now()}, "eid-header")
	logPath := filepath.Join(dir, "h.log")
	if err := runCommand(context.Background(), h, cfg, p, logPath); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(logPath)
	if strings.Contains(string(raw), "s3cr3t-stage") {
		t.Fatalf("secret leaked raw via attempt header: %s", raw)
	}
	if !strings.Contains(string(raw), redact.DefaultMarker) {
		t.Fatalf("expected header to be redacted: %s", raw)
	}
	if !strings.Contains(string(raw), "event=stage_failed") {
		t.Fatalf("header must still carry non-secret metadata: %s", raw)
	}
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunCommand_Success_StdinAndEnv(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.log")
	script := writeScript(t, dir, "capture.sh", `#!/bin/sh
cat > "`+out+`.payload"
printf '%s|%s|%s|%s' "$AFM_HOOK_EVENT" "$AFM_RUN_ID" "$AFM_STAGE_ID" "$AFM_FLOW_NAME" > "`+out+`"
`)
	h := Hook{ID: "cap", Command: script, Timeout: 5 * time.Second}
	cfg := DispatcherConfig{FlowName: "fl", RunID: "run-1", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventStageFailed, StageID: "deploy", Time: time.Now()}, "eid-1")
	logPath := filepath.Join(dir, "hook.log")

	if err := runCommand(context.Background(), h, cfg, p, logPath); err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != "stage_failed|run-1|deploy|fl" {
		t.Fatalf("env capture: %q", got)
	}
	payloadRaw, _ := os.ReadFile(out + ".payload")
	if !strings.Contains(string(payloadRaw), `"schema_version":1`) || !strings.Contains(string(payloadRaw), `"event":"stage_failed"`) {
		t.Fatalf("payload: %s", payloadRaw)
	}
	logRaw, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logRaw), "stage_failed") {
		t.Fatalf("log must mention event: %s", logRaw)
	}
}

func TestRunCommand_RetriesThenSuccess(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "attempts")
	script := writeScript(t, dir, "flaky.sh", `#!/bin/sh
n=$(cat "`+marker+`" 2>/dev/null || echo 0)
n=$((n+1))
echo "$n" > "`+marker+`"
[ "$n" -ge 3 ] || exit 1
`)
	h := Hook{ID: "flaky", Command: script, Timeout: 5 * time.Second, Retries: 3}
	cfg := DispatcherConfig{RunID: "r", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted, Time: time.Now()}, "eid-2")

	start := time.Now()
	if err := runCommand(context.Background(), h, cfg, p, filepath.Join(dir, "h.log")); err != nil {
		t.Fatalf("expected eventual success: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 2*hookRetryBackoff { // минимум 2 паузы между 3 попытками
		t.Fatalf("backoff not applied: %v", elapsed)
	}
}

func TestRunCommand_FinalFailure(t *testing.T) {
	dir := t.TempDir()
	h := Hook{ID: "bad", Command: "exit 7", Timeout: 5 * time.Second, Retries: 1}
	cfg := DispatcherConfig{RunID: "r", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted, Time: time.Now()}, "eid-3")

	err := runCommand(context.Background(), h, cfg, p, filepath.Join(dir, "h.log"))
	if err == nil || !strings.Contains(err.Error(), "exit status") {
		t.Fatalf("want exit-status error, got %v", err)
	}
}

func TestRunCommand_TimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	// скрипт порождает внучка sleep и сам висит: kill только прямого ребёнка
	// оставил бы pipe открытым (урок из pkg/executor — killProcessGroup).
	script := writeScript(t, dir, "hang.sh", `#!/bin/sh
sleep 30 &
sleep 30
`)
	h := Hook{ID: "hang", Command: script, Timeout: 300 * time.Millisecond}
	cfg := DispatcherConfig{RunID: "r", RunDir: dir, RootDir: dir}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted, Time: time.Now()}, "eid-4")

	start := time.Now()
	err := runCommand(context.Background(), h, cfg, p, filepath.Join(dir, "h.log"))
	if err == nil {
		t.Fatal("want timeout error")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout did not kill the group: %v", time.Since(start))
	}
}

func TestBuildEnv_InheritEnv_StripsBrowserTransport(t *testing.T) {
	t.Setenv("AFM_BROWSER_TRANSPORT_TOKEN", "tok")
	t.Setenv("AFM_BROWSER_ENDPOINT", "host.docker.internal:1")
	cfg := DispatcherConfig{RunID: "r"}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")
	env := buildEnv(Hook{ID: "h", InheritEnv: true}, cfg, p)
	for _, kv := range env {
		if strings.HasPrefix(kv, "AFM_BROWSER_") {
			t.Fatalf("inherit_env hook must not receive %q", kv)
		}
	}
}

func TestAfmVars_FlowCycle(t *testing.T) {
	build := func(cfg DispatcherConfig, ev EventType) []string {
		return afmVars(cfg, BuildPayload(cfg, Event{Type: ev}, "id"))
	}
	if env := build(DispatcherConfig{RunID: "r1", Cycle: 1, MaxCycles: 0}, EventFlowStarted); !hasEnv(env, "AFM_FLOW_CYCLE", "1") {
		t.Fatalf("cycle 1: %v", env)
	}
	if env := build(DispatcherConfig{RunID: "r2", Cycle: 2, PreviousRunID: "r1"}, EventFlowRepeated); !hasEnv(env, "AFM_FLOW_CYCLE", "2") {
		t.Fatalf("cycle 2: %v", env)
	}
	if env := build(DispatcherConfig{RunID: "r1"}, EventFlowStarted); hasEnvKey(env, "AFM_FLOW_CYCLE") {
		t.Fatalf("AFM_FLOW_CYCLE must be absent outside repeat: %v", env)
	}
}

// Вложенный `afm run` из hook-а repeat-рана наследует чужой AFM_FLOW_CYCLE; hook не-repeat рана не должен его видеть
// вовсе (переменная отсутствует, а не пустая: `${AFM_FLOW_CYCLE+x}` должен быть пуст).
func TestBuildEnv_FlowCycle(t *testing.T) {
	t.Setenv("AFM_FLOW_CYCLE", "99")
	build := func(inherit bool, cycle int) []string {
		cfg := DispatcherConfig{RunID: "r", Cycle: cycle}
		p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")
		return buildEnv(Hook{ID: "h", InheritEnv: inherit}, cfg, p)
	}
	if env := build(false, 0); hasEnvKey(env, "AFM_FLOW_CYCLE") {
		t.Fatalf("minimal env, no repeat: AFM_FLOW_CYCLE must be absent: %v", env)
	}
	if env := build(true, 0); hasEnvKey(env, "AFM_FLOW_CYCLE") {
		t.Fatalf("inherited env, no repeat: AFM_FLOW_CYCLE must be absent: %v", env)
	}
	env := build(true, 2)
	if !hasEnv(env, "AFM_FLOW_CYCLE", "2") || hasEnv(env, "AFM_FLOW_CYCLE", "99") {
		t.Fatalf("inherited env, cycle 2: want only AFM_FLOW_CYCLE=2: %v", env)
	}
}

func TestBuildEnv_BaseEnvReplacesTheProcessEnvironment(t *testing.T) {
	t.Setenv("PROCESS_ONLY", "process")
	base := []string{"PATH=/run/bin", "RUN_ONLY=run", "AFM_HOOK_SECRET_0_0=transport", "PATH=/run/last"}
	cfg := DispatcherConfig{RunID: "r", BaseEnv: base}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")

	minimal := buildEnv(Hook{ID: "h"}, cfg, p)
	if !hasEnv(minimal, "PATH", "/run/last") || hasEnvKey(minimal, "RUN_ONLY") || hasEnvKey(minimal, "PROCESS_ONLY") {
		t.Fatalf("minimal env must take the whitelist from BaseEnv, its last PATH: %v", minimal)
	}
	inherited := buildEnv(Hook{ID: "h", InheritEnv: true}, cfg, p)
	if !hasEnv(inherited, "RUN_ONLY", "run") || hasEnvKey(inherited, "PROCESS_ONLY") || hasEnvKey(inherited, "AFM_HOOK_SECRET_0_0") {
		t.Fatalf("inherit_env must take BaseEnv without transport variables: %v", inherited)
	}
	if base[2] != "AFM_HOOK_SECRET_0_0=transport" {
		t.Fatalf("BaseEnv of the caller was modified: %v", base)
	}
}

func TestRunCommand_LookPathFindsTheShell(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	// A "shell" that only records it ran: the process PATH would find the real sh instead.
	shell := writeScript(t, dir, "fake-sh", "#!/bin/sh\necho fake-shell > \""+out+"\"\n")
	var asked string
	cfg := DispatcherConfig{RunID: "r", RootDir: dir, LookPath: func(file string) (string, error) {
		asked = file
		return shell, nil
	}}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")
	if err := runCommand(context.Background(), Hook{ID: "h", Command: "exit 3", Timeout: 5 * time.Second}, cfg, p, filepath.Join(dir, "hook.log")); err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	if got, _ := os.ReadFile(out); asked != "sh" || strings.TrimSpace(string(got)) != "fake-shell" {
		t.Fatalf("asked %q, shell output %q: the hook must run in the sh LookPath found", asked, got)
	}
}

func TestRunCommand_FailedShellSearchFailsTheAttempt(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "hook.log")
	cfg := DispatcherConfig{RunID: "r", RootDir: dir, LookPath: func(string) (string, error) {
		return "", errors.New("sh not found in the run's PATH")
	}}
	p := BuildPayload(cfg, Event{Type: EventFlowStarted}, "id")
	err := runCommand(context.Background(), Hook{ID: "h", Command: "true", Timeout: 5 * time.Second}, cfg, p, logPath)
	if err == nil || !strings.Contains(err.Error(), "sh not found") {
		t.Fatalf("err = %v, want the failed search", err)
	}
	if logRaw, _ := os.ReadFile(logPath); !strings.Contains(string(logRaw), "sh not found") {
		t.Fatalf("the log must record the failed attempt: %s", logRaw)
	}
}
