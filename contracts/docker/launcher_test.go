package docker_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

func TestExitOnFailDockerTransport(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		set         bool
	}{
		{name: "unset"},
		{name: "empty", set: true},
		{name: "enabled", value: "1", set: true},
		{name: "disabled", value: "false", set: true},
		{name: "normalized in container", value: " YeS ", set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_EXIT_ON_FAIL", tc.value)
			if !tc.set {
				if err := os.Unsetenv("AFM_EXIT_ON_FAIL"); err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			var argv []string
			docker.SetExecFunc(func(_ string, args, _ []string) error {
				argv = args
				return &docker.SubprocessExitError{Code: 1}
			})
			t.Cleanup(docker.ResetExecFunc)
			extra := []string{"run", "flow.yaml", "--exit-on-fail=false"}
			err := docker.ReExec(docker.ReExecConfig{Image: "afm-test", ProjectDir: dir, ExtraArgs: extra})
			var exitErr *docker.SubprocessExitError
			if !errors.As(err, &exitErr) || exitErr.Code != 1 {
				t.Fatalf("container error = %v, want code 1", err)
			}
			var forwarded []string
			for i, arg := range argv {
				if strings.HasPrefix(arg, "AFM_EXIT_ON_FAIL") {
					if i == 0 || argv[i-1] != "-e" {
						t.Fatalf("env argument lacks -e: %v", argv)
					}
					forwarded = append(forwarded, arg)
				}
			}
			var want []string
			if tc.set {
				want = []string{"AFM_EXIT_ON_FAIL=" + tc.value}
			}
			if !slices.Equal(forwarded, want) {
				t.Errorf("forwarded env = %q, want %q", forwarded, want)
			}
			if len(argv) < len(extra) || !slices.Equal(argv[len(argv)-len(extra):], extra) {
				t.Errorf("explicit false override lost: %v", argv)
			}
		})
	}
}

func TestScanCommands_SkipsGenerated(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "glm51")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "glm51"},
		},
	}
	mounts := docker.ScanCommands(f, "claude", map[string]bool{"glm51": true})
	if len(mounts) != 0 {
		t.Errorf("generated command must not be mounted, got %d: %v", len(mounts), mounts)
	}

	mounts2 := docker.ScanCommands(f, "claude", nil)
	if len(mounts2) != 1 {
		t.Errorf("non-generated command must be mounted, got %d", len(mounts2))
	}
}

func TestScanCommands_SkipsClaude(t *testing.T) {
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude"},
			{ID: "s2", Command: ""},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 0 {
		t.Errorf("expected 0 mounts, got %d: %v", len(mounts), mounts)
	}
}

func TestScanCommands_FindsBinary(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "myagent")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "myagent"},
			{ID: "s2", Command: "claude"},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 1 {
		t.Fatalf("expected 1 mount, got %d", len(mounts))
	}
	if mounts[0].ContainerName != "myagent" {
		t.Errorf("ContainerName: got %q, want myagent", mounts[0].ContainerName)
	}
	if mounts[0].HostPath != binPath {
		t.Errorf("HostPath: got %q, want %q", mounts[0].HostPath, binPath)
	}
}

func TestScanCommands_DeduplicatesCommands(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "glm51")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "glm51"},
			{ID: "s2", Command: "glm51"},
			{ID: "s3", Command: "glm51"},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 1 {
		t.Errorf("expected 1 unique mount, got %d", len(mounts))
	}
}

func TestScanCommands_GlobalCmdMounted(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "glm51")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name:   "test",
		Stages: []flow.Stage{{ID: "s1", Command: ""}},
	}
	mounts := docker.ScanCommands(f, "glm51", nil)
	if len(mounts) != 1 {
		t.Fatalf("expected 1 mount for global cmd, got %d", len(mounts))
	}
	if mounts[0].HostPath != binPath {
		t.Errorf("HostPath: got %q, want %q", mounts[0].HostPath, binPath)
	}
}

func TestScanCommands_SkipsMissingBinary(t *testing.T) {
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "nonexistent-binary-xyz-42"},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 0 {
		t.Errorf("expected 0 mounts for missing binary, got %d", len(mounts))
	}
}

func TestScanCommands_NilFlow(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "glm51")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	mounts := docker.ScanCommands(nil, "glm51", nil)
	if len(mounts) != 1 {
		t.Fatalf("expected 1 mount for global cmd with nil flow, got %d: %v", len(mounts), mounts)
	}
	if mounts[0].ContainerName != "glm51" {
		t.Errorf("ContainerName: got %q, want %q", mounts[0].ContainerName, "glm51")
	}

	if got := docker.ScanCommands(nil, "claude", nil); len(got) != 0 {
		t.Errorf("expected 0 mounts for claude global cmd with nil flow, got %d: %v", len(got), got)
	}
}

func TestScanCommands_VerifyOnlyCommandIsMounted(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "codex")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.VerifySpec{
				Steps: []flow.VerifyStep{{Kind: flow.VerifyAgent, Command: "codex"}},
			}},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 1 || mounts[0].ContainerName != "codex" {
		t.Fatalf("expected verify-only command codex to be mounted, got %v", mounts)
	}
}

// shell verify не ссылается на агента, mount не нужен
func TestScanCommands_ShellVerifyNoExtraCommand(t *testing.T) {
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.NewShellVerify("echo ok")},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 0 {
		t.Errorf("shell-only verify must not add mounts, got %v", mounts)
	}
}

func TestScanCommands_VerifyStepsDedupeWithinStage(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "codex")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.VerifySpec{
				Steps: []flow.VerifyStep{
					{Kind: flow.VerifyAgent, Command: "codex"},
					{Kind: flow.VerifyAgent, Command: "codex"},
				},
			}},
		},
	}
	mounts := docker.ScanCommands(f, "claude", nil)
	if len(mounts) != 1 {
		t.Errorf("expected 1 deduplicated mount, got %d: %v", len(mounts), mounts)
	}
}

func TestUsedRecipeCommands_VerifyOnlyCommand(t *testing.T) {
	recipes := map[string]config.AgentRecipe{
		"codex": {Type: config.RecipeTypeCodex},
	}
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.VerifySpec{
				Steps: []flow.VerifyStep{{Kind: flow.VerifyAgent, Command: "codex"}},
			}},
		},
	}
	used := docker.UsedRecipeCommands(f, "claude", recipes)
	if !used["codex"] {
		t.Errorf("expected verify-only recipe command codex to be discovered, got %v", used)
	}
}

func TestUsesCodex_VerifyOnlyDirectCommand(t *testing.T) {
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.VerifySpec{
				Steps: []flow.VerifyStep{{Kind: flow.VerifyAgent, Command: "codex-as-claude"}},
			}},
		},
	}
	if !docker.UsesCodex(f, "claude", nil) {
		t.Error("expected true for verify-only codex-as-claude command")
	}
}

func TestUsesCodex_VerifyOnlyRecipeType(t *testing.T) {
	all := map[string]config.AgentRecipe{
		"codex": {Type: config.RecipeTypeCodex},
	}
	f := &flow.Flow{
		Name: "test",
		Stages: []flow.Stage{
			{ID: "s1", Command: "claude", Verify: flow.VerifySpec{
				Steps: []flow.VerifyStep{{Kind: flow.VerifyAgent, Command: "codex"}},
			}},
		},
	}
	usedRecipes := docker.UsedRecipes(f, "claude", all)
	if !docker.UsesCodex(f, "claude", usedRecipes) {
		t.Error("expected true when verify-only recipe has type codex")
	}
}

func TestUsedRecipes_NilFlow(t *testing.T) {
	all := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1"},
		"glm52": {Model: "glm-5.2"},
	}
	got := docker.UsedRecipes(nil, "glm51", all)
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 recipe for nil flow, got %d: %v", len(got), got)
	}
	if _, ok := got["glm51"]; !ok {
		t.Errorf("expected glm51 recipe present, got %v", got)
	}
	if _, ok := got["glm52"]; ok {
		t.Errorf("glm52 must not be included (not the global command), got %v", got)
	}
}

func TestReExec_BuildsDockerArgs(t *testing.T) {
	var capturedArgv0 string
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgv0 = argv0
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	dockerBin := filepath.Join(dir, "docker")
	if err := os.WriteFile(dockerBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:      "akopichin/afm:latest",
		ProjectDir: "/home/user/myproject",
		Commands: []docker.CommandMount{
			{HostPath: "/usr/local/bin/glm51", ContainerName: "glm51"},
		},
		DashboardPort: 9876,
		ExtraMounts:   config.ExtraMounts{{Path: "~/.ai-free"}},
		ExtraArgs:     []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}

	if capturedArgv0 != dockerBin {
		t.Errorf("argv0: got %q, want %q", capturedArgv0, dockerBin)
	}

	argsStr := strings.Join(capturedArgs, " ")
	home, _ := os.UserHomeDir()

	checks := []string{
		"docker run --rm --init", // tini as PID 1 reaps orphaned agent descendants
		"-p 127.0.0.1:9876:9876", // dashboard всегда публикуется только на loopback
		"-v /home/user/myproject:/home/user/myproject",
		":/home/afm/.claude", // хост-путь зависит от ОС, проверяем контейнерную часть (= HOME контейнера)
		":/home/afm/.afm",
		"-w /home/user/myproject",
		"-v /usr/local/bin/glm51:/usr/local/bin/glm51:ro",
		home + "/.ai-free:/home/afm/.ai-free:ro", // extra_mount: хост home/.ai-free → контейнер /home/afm/.ai-free ($HOME)
		"-e AFM_IN_DOCKER=1",
		"-e AFM_HOST_UID=", // привилегии дропаются до хостового uid (entrypoint gosu)
		"-e AFM_HOST_GID=",
		"akopichin/afm:latest",
		"run flow.yaml",
	}
	for _, check := range checks {
		if !strings.Contains(argsStr, check) {
			t.Errorf("args missing %q\nfull args: %s", check, argsStr)
		}
	}
}

// свои флаги до флагов afm: при повторе Docker берёт последний
func TestReExec_RunArgsBeforeOwnFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var argv []string
	docker.SetExecFunc(func(_ string, args, _ []string) error {
		argv = args
		return nil
	})
	t.Cleanup(docker.ResetExecFunc)

	runArgs := []string{"--memory=8g", "--env=AFM_IN_DOCKER=0"}
	if err := docker.ReExec(docker.ReExecConfig{Image: "img", ProjectDir: dir, RunArgs: runArgs, ExtraArgs: []string{"run"}}); err != nil {
		t.Fatalf("ReExec: %v", err)
	}

	want := []string{"docker", "run", "--memory=8g", "--env=AFM_IN_DOCKER=0", "--rm", "--init"}
	if !slices.Equal(argv[:len(want)], want) {
		t.Errorf("argv starts with %q, want %q", argv[:len(want)], want)
	}
	if !slices.Contains(argv[len(want):], "AFM_IN_DOCKER=1") {
		t.Errorf("afm's own value must come after the user's: %q", argv)
	}
	if !slices.Equal(argv[len(argv)-2:], []string{"img", "run"}) {
		t.Errorf("argv must end with the image and afm's arguments: %q", argv)
	}
}

// по умолчанию Docker ждёт 10 с; период задаёт вызывающий, в целых секундах вверх
func TestReExec_StopTimeout(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    []string
	}{
		{name: "unset keeps the argv", timeout: 0},
		{name: "whole seconds", timeout: 125 * time.Second, want: []string{"--stop-timeout=125"}},
		{name: "a fraction rounds up", timeout: 110*time.Second + time.Millisecond, want: []string{"--stop-timeout=111"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var argv []string
			docker.SetExecFunc(func(_ string, args, _ []string) error {
				argv = args
				return nil
			})
			t.Cleanup(docker.ResetExecFunc)
			err := docker.ReExec(docker.ReExecConfig{Image: "img", ProjectDir: dir, ExtraArgs: []string{"run"}, StopTimeout: tc.timeout})
			if err != nil {
				t.Fatalf("ReExec: %v", err)
			}
			var got []string
			for _, arg := range argv {
				if strings.HasPrefix(arg, "--stop-timeout") {
					got = append(got, arg)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("stop flags = %q, want %q; argv: %v", got, tc.want, argv)
			}
			if !slices.Equal(argv[:4], []string{"docker", "run", "--rm", "--init"}) {
				t.Errorf("argv does not start with docker run --rm --init: %v", argv)
			}
		})
	}
}

func TestReExec_PassesHostTimeZone(t *testing.T) {
	t.Setenv("TZ", "Asia/Tokyo")

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	dockerBin := filepath.Join(dir, "docker")
	if err := os.WriteFile(dockerBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:      "akopichin/afm:latest",
		ProjectDir: "/tmp/proj",
		ExtraArgs:  []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}

	argsStr := strings.Join(capturedArgs, " ")
	for _, check := range []string{
		"-e AFM_HOST_TIME_ZONE=Asia/Tokyo",
		"-e AFM_HOST_UTC_OFFSET_MINUTES=540",
	} {
		if !strings.Contains(argsStr, check) {
			t.Errorf("args missing %q\nfull args: %s", check, argsStr)
		}
	}
}

func TestReExec_MountsUnnamedHostZoneFile(t *testing.T) {
	data, err := os.ReadFile("/usr/share/zoneinfo/America/New_York")
	if err != nil {
		t.Skipf("zone file unavailable: %v", err)
	}
	zoneFile := filepath.Join(t.TempDir(), "custom-zone")
	if err := os.WriteFile(zoneFile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", zoneFile)

	var capturedArgs []string
	docker.SetExecFunc(func(_ string, argv []string, _ []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if err := docker.ReExec(docker.ReExecConfig{Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj"}); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(capturedArgs, " ")
	if strings.Contains(args, "-v "+zoneFile+":") {
		t.Errorf("original TZ file exposed in Docker mount: %s", args)
	}
	const suffix = ":/tmp/afm-host-zoneinfo:ro"
	var copiedPath string
	for i := 0; i+1 < len(capturedArgs); i++ {
		if capturedArgs[i] == "-v" && strings.HasSuffix(capturedArgs[i+1], suffix) {
			copiedPath = strings.TrimSuffix(capturedArgs[i+1], suffix)
		}
	}
	if copiedPath == "" {
		t.Fatalf("validated TZif copy not mounted: %s", args)
	}
	copiedData, err := os.ReadFile(copiedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copiedData, data) {
		t.Error("mounted zone copy differs from validated TZif")
	}
	if !strings.Contains(args, "-e AFM_HOST_ZONE_FILE=/tmp/afm-host-zoneinfo") {
		t.Errorf("zone file transport missing: %s", args)
	}
}

func TestReExec_InvalidTZFileIsNotMounted(t *testing.T) {
	privateFile := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(privateFile, []byte("private non-zone data"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", privateFile)
	var capturedArgs []string
	docker.SetExecFunc(func(_ string, argv []string, _ []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if err := docker.ReExec(docker.ReExecConfig{Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj"}); err != nil {
		t.Fatal(err)
	}
	for _, arg := range capturedArgs {
		if strings.Contains(arg, "afm-host-zoneinfo") || strings.Contains(arg, privateFile) {
			t.Errorf("invalid TZ file mounted or transported: %v", capturedArgs)
		}
	}
}

func TestReExec_DockerNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // пустая PATH: docker не найдётся
	err := docker.ReExec(docker.ReExecConfig{
		Image:      "akopichin/afm:latest",
		ProjectDir: "/tmp/proj",
		ExtraArgs:  []string{"run", "flow.yaml"},
	})
	if err == nil {
		t.Fatal("expected error when docker not in PATH")
	}
}

func TestReExec_PassthroughEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-test-key")
	t.Setenv("ANTHROPIC_BASE_URL", "https://custom.api")

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	dockerBin := filepath.Join(dir, "docker")
	if err := os.WriteFile(dockerBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if err := docker.ReExec(docker.ReExecConfig{
		Image:      "akopichin/afm:latest",
		ProjectDir: "/tmp/proj",
		ExtraArgs:  []string{"run", "flow.yaml"},
	}); err != nil {
		t.Fatal(err)
	}

	argsStr := strings.Join(capturedArgs, " ")
	// bare-форма `-e KEY`, чтобы секрет не попал в argv и `ps aux`
	if !strings.Contains(argsStr, "-e ANTHROPIC_API_KEY") {
		t.Errorf("ANTHROPIC_API_KEY bare flag not passed: %s", argsStr)
	}
	if !strings.Contains(argsStr, "-e ANTHROPIC_BASE_URL") {
		t.Errorf("ANTHROPIC_BASE_URL bare flag not passed: %s", argsStr)
	}
	if strings.Contains(argsStr, "-e ANTHROPIC_API_KEY=sk-test-key") {
		t.Errorf("ANTHROPIC_API_KEY leaked in argv with value: %s", argsStr)
	}
	if strings.Contains(argsStr, "-e ANTHROPIC_BASE_URL=https://custom.api") {
		t.Errorf("ANTHROPIC_BASE_URL leaked in argv with value: %s", argsStr)
	}
}

func TestReExec_ForwardsAccounting(t *testing.T) {
	run := func(t *testing.T, envVal string, setEnv bool) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		if setEnv {
			t.Setenv("AFM_ACCOUNTING", envVal)
		} else {
			_ = os.Unsetenv("AFM_ACCOUNTING")
		}

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	for _, v := range []string{"0", "1"} {
		t.Run("forwards "+v, func(t *testing.T) {
			if got := run(t, v, true); !strings.Contains(got, "-e AFM_ACCOUNTING="+v) {
				t.Errorf("AFM_ACCOUNTING=%s not forwarded by value: %s", v, got)
			}
		})
	}
	t.Run("unset forwards nothing", func(t *testing.T) {
		if got := run(t, "", false); strings.Contains(got, "AFM_ACCOUNTING") {
			t.Errorf("AFM_ACCOUNTING must not appear when unset: %s", got)
		}
	})
}

func TestReExec_ForwardsSideAgentEnv(t *testing.T) {
	run := func(t *testing.T, envVal string, setEnv bool) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		if setEnv {
			t.Setenv("AFM_SIDEAGENT", envVal)
		} else {
			_ = os.Unsetenv("AFM_SIDEAGENT")
		}

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	for _, v := range []string{"0", "1"} {
		t.Run("forwards "+v, func(t *testing.T) {
			if got := run(t, v, true); !strings.Contains(got, "-e AFM_SIDEAGENT="+v) {
				t.Errorf("AFM_SIDEAGENT=%s not forwarded by value: %s", v, got)
			}
		})
	}
	t.Run("unset forwards nothing", func(t *testing.T) {
		if got := run(t, "", false); strings.Contains(got, "AFM_SIDEAGENT") {
			t.Errorf("AFM_SIDEAGENT must not appear when unset: %s", got)
		}
	})
}

func TestReExec_ForwardsAddStageEnv(t *testing.T) {
	run := func(t *testing.T, envVal string) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		t.Setenv("AFM_ADD_STAGE", envVal)

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	for _, v := range []string{"0", "1"} {
		t.Run("forwards "+v, func(t *testing.T) {
			if got := run(t, v); !strings.Contains(got, "-e AFM_ADD_STAGE="+v) {
				t.Errorf("AFM_ADD_STAGE=%s not forwarded by value: %s", v, got)
			}
		})
	}
	t.Run("empty forwards nothing", func(t *testing.T) {
		if got := run(t, ""); strings.Contains(got, "AFM_ADD_STAGE") {
			t.Errorf("AFM_ADD_STAGE must not appear when empty (must not be invented): %s", got)
		}
	})
}

// the container reads the limits again, so they must be forwarded
func TestReExec_ForwardsParallelLimitsEnv(t *testing.T) {
	names := []string{"AFM_MAX_PARALLEL", "AFM_MAX_PARALLEL_TOTAL"}
	run := func(t *testing.T, value string) []string {
		var capturedArgs []string
		docker.SetExecFunc(func(_ string, argv []string, _ []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		for _, name := range names {
			t.Setenv(name, value)
		}
		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return capturedArgs
	}
	for _, value := range []string{"0", "3"} {
		args := run(t, value)
		for _, name := range names {
			if !slices.Contains(args, name+"="+value) {
				t.Errorf("%s=%s is not forwarded by value: %q", name, value, args)
			}
		}
	}
	for _, name := range names {
		if got := strings.Join(run(t, ""), " "); strings.Contains(got, name) {
			t.Errorf("an empty %s must not appear: %s", name, got)
		}
	}
}

func TestReExec_ForwardsHideAttachHelpersEnv(t *testing.T) {
	run := func(t *testing.T, set bool, envVal string) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		t.Setenv("AFM_HIDE_ATTACH_HELPERS", envVal)
		if !set {
			_ = os.Unsetenv("AFM_HIDE_ATTACH_HELPERS") // t.Setenv above restores the original on cleanup
		}

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	for _, v := range []string{"0", "1"} {
		t.Run("forwards "+v, func(t *testing.T) {
			if got := run(t, true, v); !strings.Contains(got, "-e AFM_HIDE_ATTACH_HELPERS="+v) {
				t.Errorf("AFM_HIDE_ATTACH_HELPERS=%s not forwarded by value: %s", v, got)
			}
		})
	}
	t.Run("empty forwards nothing", func(t *testing.T) {
		if got := run(t, true, ""); strings.Contains(got, "AFM_HIDE_ATTACH_HELPERS") {
			t.Errorf("empty AFM_HIDE_ATTACH_HELPERS must not appear (must not be invented): %s", got)
		}
	})
	t.Run("unset forwards nothing", func(t *testing.T) {
		if got := run(t, false, ""); strings.Contains(got, "AFM_HIDE_ATTACH_HELPERS") {
			t.Errorf("unset AFM_HIDE_ATTACH_HELPERS must not appear (must not be invented): %s", got)
		}
	})
}

// в контейнере stdout это TTY, поэтому NO_COLOR хоста должен доехать
func TestDockerReExec_ForwardsNoColor(t *testing.T) {
	run := func(t *testing.T, envVal string) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		t.Setenv("NO_COLOR", envVal)

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	t.Run("set forwards by value", func(t *testing.T) {
		if got := run(t, "1"); !strings.Contains(got, "-e NO_COLOR=1") {
			t.Errorf("NO_COLOR=1 not forwarded by value: %s", got)
		}
	})
	t.Run("empty forwards nothing", func(t *testing.T) {
		if got := run(t, ""); strings.Contains(got, "NO_COLOR") {
			t.Errorf("NO_COLOR must not appear when empty (must not be invented): %s", got)
		}
	})
}

// An unset host env must not be invented, or host and container would diverge.
func TestDockerReExec_ForwardsExplicitCollaborationEnv(t *testing.T) {
	run := func(t *testing.T, envVal string, setEnv bool) string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		if setEnv {
			t.Setenv("AFM_COLLABORATION", envVal)
		} else {
			_ = os.Unsetenv("AFM_COLLABORATION")
		}

		if err := docker.ReExec(docker.ReExecConfig{
			Image:      "akopichin/afm:latest",
			ProjectDir: "/tmp/proj",
			ExtraArgs:  []string{"run", "flow.yaml"},
		}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(capturedArgs, " ")
	}

	for _, v := range []string{"0", "1"} {
		t.Run("forwards "+v, func(t *testing.T) {
			if got := run(t, v, true); !strings.Contains(got, "-e AFM_COLLABORATION="+v) {
				t.Errorf("AFM_COLLABORATION=%s not forwarded by value: %s", v, got)
			}
		})
	}
	t.Run("unset forwards nothing", func(t *testing.T) {
		if got := run(t, "", false); strings.Contains(got, "AFM_COLLABORATION") {
			t.Errorf("AFM_COLLABORATION must not appear when unset (must not be invented): %s", got)
		}
	})
}

func TestReExec_RecipeTransientEnv_NoMount(t *testing.T) {
	tokFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokFile, []byte("secret-value\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	recipes := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1", Auth: config.RecipeAuth{From: "file:" + tokFile, To: "env:ANTHROPIC_AUTH_TOKEN"}},
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image:       "akopichin/afm:latest",
		ProjectDir:  "/tmp/proj",
		ExtraArgs:   []string{"run", "flow.yaml"},
		Recipes:     recipes,
		SecretsFile: "",
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}

	argsStr := strings.Join(capturedArgs, " ")
	if !strings.Contains(argsStr, "-e AFM_SECRET_GLM51") {
		t.Errorf("missing transient -e AFM_SECRET_GLM51: %s", argsStr)
	}
	if strings.Contains(argsStr, "secret-value") {
		t.Errorf("secret value leaked into argv: %s", argsStr)
	}
	// url читается из cfg в контейнере
	if strings.Contains(argsStr, "AFM_URL_") {
		t.Errorf("AFM_URL_ must not be passed: %s", argsStr)
	}
	if err := os.Unsetenv("AFM_SECRET_GLM51"); err != nil {
		t.Fatal(err)
	}
}

func TestReExec_RecipeMissingSecretFailFast(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	recipes := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1", Auth: config.RecipeAuth{From: "file:" + filepath.Join(t.TempDir(), "nope"), To: "env:ANTHROPIC_AUTH_TOKEN"}},
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj", Recipes: recipes,
	})
	if err == nil {
		t.Fatal("expected fail-fast on missing secret")
	}
	if !strings.Contains(err.Error(), "glm51") {
		t.Errorf("error should name the agent: %v", err)
	}
}

func TestUsedRecipes_FiltersUnusedAgents(t *testing.T) {
	tokFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokFile, []byte("glm51-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}

	all := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1", Auth: config.RecipeAuth{From: "file:" + tokFile, To: "env:ANTHROPIC_AUTH_TOKEN"}},
		"glm52": {Model: "glm-5.2", Auth: config.RecipeAuth{From: "file:" + filepath.Join(t.TempDir(), "missing"), To: "env:ANTHROPIC_AUTH_TOKEN"}},
	}

	f := &flow.Flow{
		Name:   "test",
		Stages: []flow.Stage{{ID: "s1", Command: "glm51"}},
	}

	got := docker.UsedRecipes(f, "claude", all)

	if len(got) != 1 {
		t.Fatalf("expected exactly 1 used recipe (glm51), got %d: %v", len(got), got)
	}
	recipe, ok := got["glm51"]
	if !ok {
		t.Fatal("glm51 (used agent) must be present in result")
	}
	if recipe.Model != "glm-5.1" {
		t.Errorf("glm51 model: got %q, want glm-5.1", recipe.Model)
	}
	if _, present := got["glm52"]; present {
		t.Error("glm52 (defined but unused agent) must be filtered out; " +
			"its missing secret must not be able to block the run")
	}
}

// глобальная команда попадает в результат, даже если stage её не использует
func TestUsedRecipes_GlobalCommand(t *testing.T) {
	all := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1"},
	}
	f := &flow.Flow{Name: "test"}
	got := docker.UsedRecipes(f, "glm51", all)
	if len(got) != 1 || got["glm51"].Model != "glm-5.1" {
		t.Fatalf("globalCmd glm51 must be in result, got %v", got)
	}
}

// claude никогда не recipe
func TestUsedRecipes_EmptyAndClaude(t *testing.T) {
	all := map[string]config.AgentRecipe{
		"glm51": {Model: "glm-5.1"},
	}
	f := &flow.Flow{
		Name:   "test",
		Stages: []flow.Stage{{ID: "s1", Command: "claude"}},
	}
	got := docker.UsedRecipes(f, "claude", all)
	if len(got) != 0 {
		t.Errorf("claude should not be a recipe, got %v", got)
	}
}

func TestUsesCodex_DirectCommand(t *testing.T) {
	f := &flow.Flow{Stages: []flow.Stage{{ID: "s1", Command: "codex-as-claude"}}}
	if !docker.UsesCodex(f, "", nil) {
		t.Error("expected true for direct codex-as-claude stage command")
	}
}

func TestUsesCodex_GlobalCommand(t *testing.T) {
	if !docker.UsesCodex(nil, "codex-as-claude", nil) {
		t.Error("expected true for global codex-as-claude client command")
	}
}

func TestUsesCodex_RecipeType(t *testing.T) {
	recipes := map[string]config.AgentRecipe{"codex": {Type: config.RecipeTypeCodex}}
	if !docker.UsesCodex(nil, "", recipes) {
		t.Error("expected true when a used recipe has type codex")
	}
}

func TestUsesCodex_False(t *testing.T) {
	f := &flow.Flow{Stages: []flow.Stage{{ID: "s1", Command: "glm51"}}}
	recipes := map[string]config.AgentRecipe{"glm51": {Type: ""}}
	if docker.UsesCodex(f, "claude", recipes) {
		t.Error("expected false when codex is not used")
	}
}

func TestReExec_CodexStateMount_WhenPresentAndFlagged(t *testing.T) {
	homeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDir, ".codex"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj",
		ExtraArgs: []string{"run", "flow.yaml"}, MountCodexState: true,
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	argsStr := strings.Join(capturedArgs, " ")
	want := homeDir + "/.codex:/tmp/host-codex:ro"
	if !strings.Contains(argsStr, want) {
		t.Errorf("missing codex state mount %q: %s", want, argsStr)
	}
}

func TestReExec_CodexStateMount_SkippedWhenFlagFalse(t *testing.T) {
	homeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDir, ".codex"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj",
		ExtraArgs: []string{"run", "flow.yaml"}, MountCodexState: false,
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), "host-codex") {
		t.Error("codex state must not be mounted when MountCodexState=false")
	}
}

func TestReExec_CodexStateMount_SkippedWhenDirMissing(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj",
		ExtraArgs: []string{"run", "flow.yaml"}, MountCodexState: true,
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), "host-codex") {
		t.Error("codex state must not be mounted when ~/.codex does not exist")
	}
}

func hasEnvKey(args []string, key string) bool {
	for i, a := range args {
		if a != "-e" || i+1 >= len(args) {
			continue
		}
		v := args[i+1]
		if v == key || strings.HasPrefix(v, key+"=") {
			return true
		}
	}
	return false
}

func TestReExec_FileBrowserWiring(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	cfg := docker.ReExecConfig{
		Image: "img", ProjectDir: "/work/afm", DashboardPort: 8080,
		ExtraArgs:          []string{"run", "flow.yaml"},
		FileBrowserEnabled: true,
		FileRoots: docker.FileRootManifest{Version: 1, Roots: []docker.FileRootManifestEntry{
			{ID: "project", ContainerPath: "/work/afm", Kind: "project"},
		}},
	}
	if err := docker.ReExec(cfg); err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "-p 127.0.0.1:8080:8080") {
		t.Errorf("expected loopback publish, got: %s", joined)
	}
	if !hasEnvKey(capturedArgs, docker.FileRootsEnvVar) {
		t.Errorf("expected -e %s, got: %s", docker.FileRootsEnvVar, joined)
	}
}

func TestReExec_DashboardAlwaysLoopback(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	cfg := docker.ReExecConfig{
		Image: "img", ProjectDir: "/work/afm", DashboardPort: 8080,
		ExtraArgs:          []string{"run", "flow.yaml"},
		FileBrowserEnabled: false,
	}
	if err := docker.ReExec(cfg); err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "-p 127.0.0.1:8080:8080") {
		t.Errorf("expected loopback publish, got: %s", joined)
	}
	if hasEnvKey(capturedArgs, docker.FileRootsEnvVar) {
		t.Errorf("did not expect file-roots env, got: %s", joined)
	}
}

func TestReExec_ExtraMountPathResolution(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	mounts := config.ExtraMounts{
		{Path: "../shared", Browse: true},   // относительный: резолвится от ProjectDir
		{Path: "/abs/tokens", Browse: true}, // абсолютный: не меняется
		{Path: "~/.ai-free", Browse: true},  // ~: expandHome
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image:       "img",
		ProjectDir:  "/work/afm",
		ExtraMounts: mounts,
		ExtraArgs:   []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	argsStr := strings.Join(capturedArgs, " ")

	checks := []string{
		"-v /work/shared:/work/shared:ro",                   // относительный: без расхождения хост/контейнер
		"-v /abs/tokens:/abs/tokens:ro",                     // абсолютный: не изменился
		"-v " + homeDir + "/.ai-free:/home/afm/.ai-free:ro", // ~: хост-home vs контейнер-home
	}
	for _, c := range checks {
		if !strings.Contains(argsStr, c) {
			t.Errorf("missing %q in args: %s", c, argsStr)
		}
	}
	if strings.Contains(argsStr, "../shared") {
		t.Errorf("relative path must not leak raw into docker args: %s", argsStr)
	}

	// манифест должен резолвить тот же путь, что и -v
	manifest, err := docker.BuildFileRootManifest("/work/afm", mounts)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"extra-1": "/work/shared",
		"extra-2": "/abs/tokens",
		"extra-3": "/home/afm/.ai-free",
	}
	found := 0
	for _, r := range manifest.Roots {
		if r.Kind != "extra" {
			continue
		}
		found++
		if want[r.ID] != r.ContainerPath {
			t.Errorf("manifest %s container path: got %q, want %q", r.ID, r.ContainerPath, want[r.ID])
		}
	}
	if found != 3 {
		t.Fatalf("expected 3 extra roots in manifest, got %d", found)
	}
}

func TestReExec_CodexRecipeNoAuth_DoesNotFail(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	recipes := map[string]config.AgentRecipe{
		"codex": {Type: config.RecipeTypeCodex}, // Auth умышленно не задан
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj",
		ExtraArgs: []string{"run", "flow.yaml"}, Recipes: recipes,
	})
	if err != nil {
		t.Fatalf("ReExec must not fail for a no-auth codex recipe: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), "AFM_SECRET_CODEX") {
		t.Error("no-auth codex recipe must not emit an AFM_SECRET_ env var")
	}
}

func TestReExec_HookSecretTransport(t *testing.T) {
	tokFile := filepath.Join(t.TempDir(), "hook-token")
	if err := os.WriteFile(tokFile, []byte("hook-secret-value\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("TG_TOKEN", "env-secret-value")

	// "tg-notify" и "TG_NOTIFY" после sanitize схлопнулись бы в одно имя
	hooks := []lifecyclehooks.RegisteredHook{
		{Hook: lifecyclehooks.Hook{ID: "tg-notify", Command: "true", Env: map[string]lifecyclehooks.SecretRef{ //nolint:gosec // test fixture, not a real secret
			"TOKEN": "env:TG_TOKEN",
		}}},
		{Hook: lifecyclehooks.Hook{ID: "TG_NOTIFY", Command: "true", Env: map[string]lifecyclehooks.SecretRef{
			"TOKEN": lifecyclehooks.SecretRef("file:" + tokFile),
		}}},
	}

	err := docker.ReExec(docker.ReExecConfig{
		Image:      "akopichin/afm:latest",
		ProjectDir: "/tmp/proj",
		ExtraArgs:  []string{"run", "flow.yaml"},
		Hooks:      hooks,
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	defer func() {
		_ = os.Unsetenv(lifecyclehooks.TransportName(0, 0))
		_ = os.Unsetenv(lifecyclehooks.TransportName(1, 0))
	}()

	name0 := lifecyclehooks.TransportName(0, 0)
	name1 := lifecyclehooks.TransportName(1, 0)
	if name0 == name1 {
		t.Fatalf("transport names must differ for distinct hooks: %q == %q", name0, name1)
	}

	argsStr := strings.Join(capturedArgs, " ")
	if !strings.Contains(argsStr, "-e "+name0) {
		t.Errorf("missing transient -e %s (bare): %s", name0, argsStr)
	}
	if !strings.Contains(argsStr, "-e "+name1) {
		t.Errorf("missing transient -e %s (bare): %s", name1, argsStr)
	}
	if strings.Contains(argsStr, "env-secret-value") || strings.Contains(argsStr, "hook-secret-value") {
		t.Errorf("secret value leaked into argv: %s", argsStr)
	}
	if strings.Contains(argsStr, "-v "+tokFile) {
		t.Errorf("secret file must not be mounted: %s", argsStr)
	}
	// то же env, что уйдёт docker'у как envv
	if v := os.Getenv(name0); v != "env-secret-value" {
		t.Errorf("os.Getenv(%s) = %q, want env-secret-value", name0, v)
	}
	if v := os.Getenv(name1); v != "hook-secret-value" {
		t.Errorf("os.Getenv(%s) = %q, want hook-secret-value", name1, v)
	}
}

// гейт UsesLifecycleSecrets: без Env нет AFM_HOOK_SECRET_*
func TestReExec_HookNoEnv_NoTransport(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	hooks := []lifecyclehooks.RegisteredHook{
		{Hook: lifecyclehooks.Hook{ID: "plain", Command: "true"}}, // без Env
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj",
		ExtraArgs: []string{"run", "flow.yaml"}, Hooks: hooks,
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), lifecyclehooks.HookSecretTransportPrefix) {
		t.Error("a hook without Env must not emit any AFM_HOOK_SECRET_ transport var")
	}
}

func TestReExec_HookSecretMissingFailFast(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	hooks := []lifecyclehooks.RegisteredHook{
		{Hook: lifecyclehooks.Hook{ID: "tg", Command: "true", Env: map[string]lifecyclehooks.SecretRef{ //nolint:gosec // test fixture, not a real secret
			"TOKEN": "env:NOPE_MISSING_HOOK_SECRET",
		}}},
	}
	err := docker.ReExec(docker.ReExecConfig{
		Image: "akopichin/afm:latest", ProjectDir: "/tmp/proj", Hooks: hooks,
	})
	if err == nil {
		t.Fatal("expected fail-fast on missing hook secret")
	}
	if !strings.Contains(err.Error(), "tg") {
		t.Errorf("error should name the hook: %v", err)
	}
}

func TestUsesLifecycleSecrets(t *testing.T) {
	if docker.UsesLifecycleSecrets(nil) {
		t.Error("nil hooks → false")
	}
	noEnv := []lifecyclehooks.RegisteredHook{{Hook: lifecyclehooks.Hook{ID: "a"}}}
	if docker.UsesLifecycleSecrets(noEnv) {
		t.Error("hooks without Env → false")
	}
	withEnv := []lifecyclehooks.RegisteredHook{
		{Hook: lifecyclehooks.Hook{ID: "a"}},
		{Hook: lifecyclehooks.Hook{ID: "b", Env: map[string]lifecyclehooks.SecretRef{"X": "env:X"}}},
	}
	if !docker.UsesLifecycleSecrets(withEnv) {
		t.Error("a hook with Env among others → true")
	}
}

func TestReExec_BrowserTokenNotInArgv(t *testing.T) {
	var gotArgv []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		gotArgv = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image: "img", ProjectDir: "/p",
		BrowserEnabled: true, BrowserToken: "tok-SECRET",
		BrowserEndpoint: "host.docker.internal:5001", BrowserEpoch: "ep1",
		BrowserAppHostPort: 54321, BrowserAppContainerPort: 18080,
		BrowserAppURL: "http://127.0.0.1:54321",
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	defer func() { _ = os.Unsetenv("AFM_BROWSER_TRANSPORT_TOKEN") }()

	argsStr := strings.Join(gotArgv, " ")
	for _, a := range gotArgv {
		if strings.Contains(a, "tok-SECRET") {
			t.Fatalf("token leaked into argv: %q", a)
		}
	}
	if !containsBareEnv(gotArgv, "AFM_BROWSER_TRANSPORT_TOKEN") {
		t.Fatalf("expected bare -e AFM_BROWSER_TRANSPORT_TOKEN: %s", argsStr)
	}
	if !strings.Contains(argsStr, "AFM_BROWSER_APP_URL=http://127.0.0.1:54321") {
		t.Fatalf("expected app URL baked into env before start: %s", argsStr)
	}
	if !strings.Contains(argsStr, "AFM_BROWSER_ENDPOINT=host.docker.internal:5001") {
		t.Fatalf("expected endpoint env: %s", argsStr)
	}
	if !strings.Contains(argsStr, "AFM_BROWSER_EPOCH=ep1") {
		t.Fatalf("expected epoch env: %s", argsStr)
	}
	if !strings.Contains(argsStr, "-p 127.0.0.1:54321:18080") {
		t.Fatalf("expected fixed loopback app publish 127.0.0.1:54321:18080: %s", argsStr)
	}
}

func containsBareEnv(argv []string, name string) bool {
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == "-e" && argv[i+1] == name {
			return true
		}
	}
	return false
}

func TestReExec_ForwardsWorktreeEnv(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:       "img",
		ProjectDir:  "/p",
		ExtraArgs:   []string{"run", "flow.yaml"},
		WorktreeDir: "/p/.worktrees/f",
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if !hasEnvKey(capturedArgs, docker.WorktreeEnvVar) {
		t.Fatalf("expected -e %s, got: %s", docker.WorktreeEnvVar, strings.Join(capturedArgs, " "))
	}
	if !strings.Contains(strings.Join(capturedArgs, " "), docker.WorktreeEnvVar+"=/p/.worktrees/f") {
		t.Fatalf("expected %s=/p/.worktrees/f, got: %s", docker.WorktreeEnvVar, strings.Join(capturedArgs, " "))
	}
}

func TestReExec_ForwardsSkillLibraries(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:          "img",
		ProjectDir:     "/work/afm",
		SkillLibraries: []string{"/work/afm/skills", "/ext/lib"},
		ExtraArgs:      []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	want := docker.SkillLibrariesEnvVar + "=/work/afm/skills:/ext/lib"
	if !strings.Contains(" "+strings.Join(capturedArgs, " ")+" ", " -e "+want+" ") {
		t.Fatalf("want %q in args: %s", want, strings.Join(capturedArgs, " "))
	}
}

func TestReExec_NoSkillLibrariesEnvWhenEmpty(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:       "img",
		ProjectDir:  "/p",
		ExtraMounts: config.ExtraMounts{{Path: "/ext/lib"}},
		ExtraArgs:   []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), docker.SkillLibrariesEnvVar) {
		t.Fatalf("no libraries were checked, so no %s is passed: %s", docker.SkillLibrariesEnvVar, strings.Join(capturedArgs, " "))
	}
}

func TestReExec_NoWorktreeEnvWhenEmpty(t *testing.T) {
	var capturedArgs []string
	docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
		capturedArgs = argv
		return nil
	})
	defer docker.ResetExecFunc()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	err := docker.ReExec(docker.ReExecConfig{
		Image:      "img",
		ProjectDir: "/p",
		ExtraArgs:  []string{"run", "flow.yaml"},
	})
	if err != nil {
		t.Fatalf("ReExec: %v", err)
	}
	if strings.Contains(strings.Join(capturedArgs, " "), docker.WorktreeEnvVar) {
		t.Fatalf("%s must not appear when WorktreeDir is empty, got: %s", docker.WorktreeEnvVar, strings.Join(capturedArgs, " "))
	}
}

// Safe only with resolveWorktree's guard that keeps the worktree under ProjectDir; this checks no new -v.
func TestReExec_WorktreeNeedsNoExtraMount(t *testing.T) {
	countFlag := func(argv []string, flag string) int {
		n := 0
		for _, a := range argv {
			if a == flag {
				n++
			}
		}
		return n
	}

	run := func(t *testing.T, worktreeDir string) []string {
		var capturedArgs []string
		docker.SetExecFunc(func(argv0 string, argv []string, envv []string) error {
			capturedArgs = argv
			return nil
		})
		defer docker.ResetExecFunc()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

		err := docker.ReExec(docker.ReExecConfig{
			Image:       "img",
			ProjectDir:  "/p",
			ExtraArgs:   []string{"run", "flow.yaml"},
			WorktreeDir: worktreeDir,
		})
		if err != nil {
			t.Fatalf("ReExec: %v", err)
		}
		return capturedArgs
	}

	without := run(t, "")
	with := run(t, "/p/.worktrees/f")

	mountsWithout := countFlag(without, "-v")
	mountsWith := countFlag(with, "-v")
	if mountsWith != mountsWithout {
		t.Fatalf("expected no extra -v mount for an in-ProjectDir worktree: without=%d with=%d\nwithout=%s\nwith=%s",
			mountsWithout, mountsWith, strings.Join(without, " "), strings.Join(with, " "))
	}

	if hasEnvKey(without, docker.WorktreeEnvVar) {
		t.Fatalf("baseline run must not carry %s: %s", docker.WorktreeEnvVar, strings.Join(without, " "))
	}
	if !hasEnvKey(with, docker.WorktreeEnvVar) {
		t.Fatalf("worktree run must carry %s: %s", docker.WorktreeEnvVar, strings.Join(with, " "))
	}
}

// A recipe helper command needs its wrapper and secrets, else the host binary is mounted ("exec format error").
// A non-recipe one is mounted, not generated.
func TestUsedRecipeCommands_IncludesHelperProfileCommands(t *testing.T) {
	recipes := map[string]config.AgentRecipe{
		"codex":     {Type: config.RecipeTypeCodex},
		"architect": {Model: "opus"},
	}
	f := &flow.Flow{Name: "test", Stages: []flow.Stage{{ID: "s1", Command: "claude"}}}
	used := docker.UsedRecipeCommands(f, "claude", recipes, "codex", "architect", "some-host-tool")
	if !used["codex"] || !used["architect"] || used["some-host-tool"] {
		t.Fatalf("used = %v, want codex and architect (profile recipes), not some-host-tool", used)
	}
	got := docker.UsedRecipes(f, "claude", recipes, "codex")
	if _, ok := got["codex"]; !ok {
		t.Fatalf("UsedRecipes = %v, want the helper's codex recipe", got)
	}
	mounts := docker.ScanCommandsWithExtra(f, "claude", used, []string{"codex"})
	for _, m := range mounts {
		if m.ContainerName == "codex" {
			t.Fatalf("codex must not be mounted from the host when its recipe wrapper is generated: %+v", m)
		}
	}
}
