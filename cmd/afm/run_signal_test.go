//go:build unix

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/runregistry"
)

// Сигнал остановки дочернего `afm run` — SIGINT или SIGTERM (docker stop, супервизор, отмена CI) — в любой момент,
// подготовка тоже, ведёт к одной и той же остановке: отложенные очистки выполняются, дочерние процессы не остаются.

// watchAgentPID ждёт pid из pidFile и убивает процесс в cleanup, если afm его оставил.
func watchAgentPID(t *testing.T, pidFile string) int {
	t.Helper()
	var pid int
	waitFor(t, "the child process to write its pid", func() bool {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	// A pid freed and reused by an unrelated process belongs to another group, so the pair is checked first.
	t.Cleanup(func() {
		if got, err := syscall.Getpgid(pid); err == nil && got == pgid {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return pid
}

func requireProcessGone(t *testing.T, pid int, what string) {
	t.Helper()
	waitFor(t, what+" to end", func() bool {
		gone, err := processGone(pid)
		if err != nil {
			t.Fatal(err)
		}
		return gone
	})
}

func requireNoRegistryRecord(t *testing.T, home string) {
	t.Helper()
	entries, err := os.ReadDir(runregistry.Dir(home))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the run registry still holds %d record(s) after exit: the stop skipped the cleanup", len(entries))
	}
}

// blockingGit puts a git first in PATH that hangs on the command matching the shell pattern and runs the real git
// otherwise; the returned PATH entry and the hung git's pid file are for the child's environment.
func blockingGit(t *testing.T, pattern string) (pathEnv, pidFile string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	pidFile = filepath.Join(t.TempDir(), "git.pid")
	fakeGit := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n%s) echo $$ > %s; exec sleep 600 ;;\nesac\nexec %s \"$@\"\n", pattern, pidFile, realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(fakeGit), 0o755); err != nil { //nolint:gosec // test fixture: an executable fake git
		t.Fatal(err)
	}
	return "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), pidFile
}

func requireStoppedBeforeTheRun(t *testing.T, fx *coreFixture, child *afmChild) {
	t.Helper()
	if !strings.Contains(child.out.String(), "afm: interrupted before the run started\n") {
		t.Errorf("output does not report the stop before the run:\n%s", child.out.String())
	}
	if dirs := fx.runDirs(); len(dirs) != 0 {
		t.Errorf("run dirs = %v, want none: the run started after the stop request", dirs)
	}
}

// SIGTERM во время работы стадии — та же остановка, что Ctrl+C: агент стадии завершён, порт отпущен, код 130.
func TestCoreChild_SIGTERMStopsTheRunLikeCtrlC(t *testing.T) {
	fx := newCoreFixture(t)
	pidFile := filepath.Join(t.TempDir(), "agent.pid")
	fx.write("flow.yaml", fx.flowYAML(flowSpec{script: "echo $$ > " + pidFile + "\nexec sleep 600"}))
	child := fx.startCore(t, nil)
	agent := watchAgentPID(t, pidFile)

	if err := child.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	requireProcessGone(t, agent, "the stage agent")
	requirePortFree(t, fx.port)
}

// Сигнал во время загрузки --task по URL сразу прерывает загрузку: запись реестра удалена, ран не создан, код 130.
func TestRunChild_StopDuringTaskFetchCleansUp(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	requested := make(chan struct{}, 1)
	release := make(chan struct{})
	task := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(task.Close)
	t.Cleanup(func() { close(release) })
	home := t.TempDir()

	child := fx.startCore(t, []string{"HOME=" + home}, "--task", task.URL+"/task.md")
	<-requested
	signalled := time.Now()
	if err := child.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	// The fetch's own timeout is taskFetchTimeout; the stop must not wait for it.
	if took := time.Since(signalled); took >= taskFetchTimeout/2 {
		t.Errorf("afm exited %s after the signal: the stop did not interrupt the fetch", took)
	}
	requireNoRegistryRecord(t, home)
	requireStoppedBeforeTheRun(t, fx, child)
}

// Сигнал во время `git worktree add` завершает git вместе с afm, а не оставляет его работать без блокировки флоу;
// запись реестра удалена.
func TestRunChild_StopDuringWorktreeCreationEndsGit(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	testenv.Git(t, fx.root, "init", "-q")
	testenv.Git(t, fx.root, "add", "flow.yaml")
	testenv.Git(t, fx.root, "commit", "-q", "-m", "init")
	pathEnv, pidFile := blockingGit(t, `*"worktree add"*`)

	home := t.TempDir()
	child := fx.startCore(t, []string{"HOME=" + home, pathEnv, "AFM_WORKTREES=1"})
	git := watchAgentPID(t, pidFile)
	if err := child.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	requireProcessGone(t, git, "git worktree add")
	requireNoRegistryRecord(t, home)
	requireStoppedBeforeTheRun(t, fx, child)
}

// Сигнал во время загрузки пакета --pipeline сразу прерывает `git fetch`, а не ждёт его срока: git завершён, запись
// реестра удалена, ран не создан, код 130.
func TestRunChild_StopDuringPipelinePreparationEndsTheFetch(t *testing.T) {
	fx := newCoreFixture(t)
	pathEnv, pidFile := blockingGit(t, "*fetch*")
	source := "file://" + filepath.Join(t.TempDir(), "repo.git") + "//pipelines/tpkg@main"
	home := t.TempDir()
	args := []string{"run", "--pipeline", source, "--dir", fx.root, "--mode", "core", "--port", strconv.Itoa(fx.port)}

	child := startAfmChild(t, fx.root, []string{"HOME=" + home, pathEnv}, args...)
	git := watchAgentPID(t, pidFile)
	signalled := time.Now()
	if err := child.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	if took := time.Since(signalled); took > 10*time.Second {
		t.Errorf("afm exited %s after the signal: the stop did not interrupt the fetch", took)
	}
	requireProcessGone(t, git, "git fetch")
	requireNoRegistryRecord(t, home)
	requireStoppedBeforeTheRun(t, fx, child)
}

// startDockerHostChild starts `afm run --task` of fx as the host of a Docker run, with script as the docker command,
// and returns it with its HOME and the directory of the fake docker; the space in it keeps the script's quoting honest.
func startDockerHostChild(t *testing.T, fx *coreFixture, script string, env ...string) (child *afmChild, home, bin string) {
	t.Helper()
	bin = filepath.Join(t.TempDir(), "fake bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil { //nolint:gosec // test fixture: an executable fake docker
		t.Fatal(err)
	}
	home = t.TempDir()
	child = fx.startCore(t, append([]string{
		"HOME=" + home,
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TMPDIR=" + t.TempDir(),
		"AFM_USE_DOCKER=1",
		"ANTHROPIC_API_KEY=test-key",
		afmRunTestHostEnv + "=1",
	}, env...), "--task", "the task")
	return child, home, bin
}

func requireNoTaskSnapshots(t *testing.T, fx *coreFixture) {
	t.Helper()
	if tasks, _ := os.ReadDir(filepath.Join(fx.root, config.AfmDir, "tasks")); len(tasks) != 0 {
		t.Errorf("task snapshots left after exit: %v", tasks)
	}
}

// Сигнал во время подготовки Docker re-exec (здесь — проба образа браузера) — обычная остановка до запуска: проба
// завершена, файл задачи и запись реестра удалены, `docker run` не запускался, код 130.
func TestRunChild_StopBeforeTheContainerStartsCleansUp(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	chrome := filepath.Join(t.TempDir(), "chrome")                                     // the preflight only checks for an executable; nothing launches it
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil { //nolint:gosec // test fixture: an executable stub
		t.Fatal(err)
	}
	const script = `#!/bin/sh
state=$(dirname "$0")
case "$*" in
*protocol-version*) echo $$ > "$state/probe.pid"; exec sleep 600 ;;
esac
touch "$state/container.started"
`
	child, home, bin := startDockerHostChild(t, fx, script,
		"AFM_BROWSER=", // auto: an image the probe cannot check would only disable the browser
		chromeExecutableEnv+"="+chrome)
	probe := watchAgentPID(t, filepath.Join(bin, "probe.pid"))

	if err := child.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != interruptedExitCode {
		t.Fatalf("exit code = %d, want %d; output:\n%s", code, interruptedExitCode, child.out.String())
	}
	requireProcessGone(t, probe, "the image probe")
	requireNoRegistryRecord(t, home)
	requireStoppedBeforeTheRun(t, fx, child)
	requireNoTaskSnapshots(t, fx)
	if _, err := os.Stat(filepath.Join(bin, "container.started")); err == nil {
		t.Error("docker run started the container after the stop request")
	}
	if strings.Contains(child.out.String(), "browser disabled") {
		t.Errorf("the stop is reported as a browser failure:\n%s", child.out.String())
	}
}

// Сигнал после старта контейнера docker.ReExec пересылает ему один раз, хотя afm тоже его ловит; afm ждёт контейнер,
// выходит с его кодом и выполняет очистки.
func TestRunChild_StopAfterTheContainerStartedReachesItOnce(t *testing.T) {
	fx := newCoreFixture(t)
	fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
	// docker records every TERM and ends only when the test releases it.
	const script = `#!/bin/sh
state=$(dirname "$0")
trap 'echo TERM >> "$state/signals"' TERM
echo $$ > "$state/docker.pid"
until [ -e "$state/release" ]; do sleep 0.05; done
exit 42
`
	child, home, bin := startDockerHostChild(t, fx, script)
	signals := filepath.Join(bin, "signals")
	container := watchAgentPID(t, filepath.Join(bin, "docker.pid"))

	if err := child.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "docker run to receive the forwarded signal", func() bool {
		got, _ := os.ReadFile(signals)
		return len(got) > 0
	})
	select {
	case <-child.done:
		t.Fatalf("afm exited before its container: %v\n%s", child.err, child.out.String())
	default:
	}
	if err := os.WriteFile(filepath.Join(bin, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if code := child.exitCode(t); code != 42 {
		t.Fatalf("exit code = %d, want the container's 42; output:\n%s", code, child.out.String())
	}
	requireProcessGone(t, container, "docker run")
	if got, err := os.ReadFile(signals); err != nil || string(got) != "TERM\n" {
		t.Errorf("signals docker run received = %q, %v; want one TERM", got, err)
	}
	requireNoRegistryRecord(t, home)
	requireNoTaskSnapshots(t, fx)
}

// Стоп, который пришёл во время подготовки, но ни один её шаг не заметил, останавливает команду до запуска: нет ни
// рана, ни контейнера, код 130.
func TestRun_StopRequestedDuringPreparationStartsNothing(t *testing.T) {
	for _, inDocker := range []bool{false, true} {
		t.Run(fmt.Sprintf("docker=%t", inDocker), func(t *testing.T) {
			fx := &coreFixture{cycleFixture: newExitOnFailFixture(t)}
			fx.write("flow.yaml", fx.flowYAML(flowSpec{}))
			dockerStarted := false
			if inDocker {
				t.Cleanup(config.SwapContainerMarkerPresent(func() bool { return false }))
				t.Setenv("AFM_USE_DOCKER", "1")
				t.Setenv("ANTHROPIC_API_KEY", "test-key") // preflight Docker-режима требует auth для claude
				docker.SetExecFunc(func(string, []string, []string) error {
					dockerStarted = true
					return nil
				})
				t.Cleanup(docker.ResetExecFunc)
			}
			// The owner's signal already came: every step ran, none of them looked at the context.
			stopped, stop := context.WithCancel(context.Background())
			stop()
			root := newRootCmd()
			root.SetArgs([]string{"run", fx.flowPath, "--dir", fx.root, "--port", "0"})

			var err error
			_, stderr := captureOutput(t, func() { err = root.ExecuteContext(stopped) })

			var exitErr *host.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != interruptedExitCode {
				t.Fatalf("afm run = %v, want exit code %d; stderr:\n%s", err, interruptedExitCode, stderr)
			}
			if !strings.Contains(stderr, "afm: interrupted before the run started\n") {
				t.Errorf("stderr does not report the stop before the run:\n%s", stderr)
			}
			if dirs := fx.runDirs(); len(dirs) != 0 || dockerStarted {
				t.Errorf("run dirs = %v, docker started = %t; want nothing started", dirs, dockerStarted)
			}
		})
	}
}
