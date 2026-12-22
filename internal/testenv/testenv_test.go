//go:build unix

package testenv

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// realHome is HOME before Isolate; the probes are variables Isolate must remove.
var realHome = os.Getenv("HOME")

// isolatedRoot is the directory Isolate made for this test binary; HOME, PATH stubs and temp files live in it.
func isolatedRoot() string { return filepath.Dir(os.Getenv("HOME")) }

// childEnv switches the test binary into isolateReport mode; AFM_ and GIT_ names would be cleared by Isolate.
const childEnv = "TESTENV_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		isolateReport()
		return
	}
	_ = os.Setenv("AFM_TESTENV_PROBE", "1")
	_ = os.Setenv("GIT_DIR", "/nonexistent")
	cleanup := Isolate()
	defer cleanup()
	m.Run()
}

// isolateReportData is what a child test binary tells its parent about the environment Isolate gave it.
type isolateReportData struct {
	Home, CacheDir, GoEnv string
	GitFoundRepository    bool
}

// isolateReport runs the real Isolate in the environment the parent chose and prints what it did.
func isolateReport() {
	cleanup := Isolate()
	defer cleanup()
	report := isolateReportData{Home: os.Getenv("HOME"), GoEnv: os.Getenv("GOENV")}
	if cacheDir, err := os.UserCacheDir(); err == nil {
		report.CacheDir = cacheDir
		_ = os.MkdirAll(cacheDir, 0o755)
		_ = os.WriteFile(filepath.Join(cacheDir, "probe"), nil, 0o644)
	}
	_, err := GitCommand(report.Home, "rev-parse", "--show-toplevel").Output()
	report.GitFoundRepository = err == nil
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		panic(err)
	}
}

// isolateInChild runs Isolate in a fresh test binary whose environment is the test's own plus env.
func isolateInChild(t *testing.T, env ...string) isolateReportData {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$") //nolint:gosec // G702: os.Args[0] here is the test binary itself
	cmd.Env = append(append(os.Environ(), childEnv+"=1"), env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child Isolate: %v\n%s", err, out)
	}
	var report isolateReportData
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("child Isolate printed %q: %v", out, err)
	}
	return report
}

func TestIsolate_ClearsAmbientVariables(t *testing.T) {
	allowed := map[string]bool{"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_NOSYSTEM": true, "GIT_CEILING_DIRECTORIES": true}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "AFM_") || strings.HasPrefix(name, "GIT_") && !allowed[name] {
			t.Errorf("%s survived Isolate", name)
		}
	}
	for name, want := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CEILING_DIRECTORIES": os.TempDir()} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestIsolate_MovesHomeIntoTemp(t *testing.T) {
	home := os.Getenv("HOME")
	if home == realHome || !strings.HasPrefix(home, isolatedRoot()) {
		t.Fatalf("HOME = %q, want a fresh directory under %s", home, isolatedRoot())
	}
	if got := os.Getenv("XDG_CONFIG_HOME"); !strings.HasPrefix(got, home+string(filepath.Separator)) {
		t.Fatalf("XDG_CONFIG_HOME = %q, want it inside HOME %q", got, home)
	}
}

func TestIsolate_StubsExternalTools(t *testing.T) {
	for _, name := range stubbedTools {
		out, err := exec.Command(name, "--version").CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != StubExitCode {
			t.Errorf("%s: err = %v, want exit code %d", name, err, StubExitCode)
		}
		if want := "real " + name + " must not run in tests"; !strings.Contains(string(out), want) {
			t.Errorf("%s: output %q, want %q", name, out, want)
		}
	}
}

// A per-test PATH prepend still wins over the stubs.
func TestIsolate_TestStubsComeFirst(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho fake\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if found, err := exec.LookPath("claude"); err != nil || found != filepath.Join(dir, "claude") {
		t.Fatalf("claude resolves to %q, %v; want the test's own fake", found, err)
	}
	if out, err := exec.Command("claude").Output(); err != nil || strings.TrimSpace(string(out)) != "fake" {
		t.Fatalf("claude = %q, %v; want the test's own fake", out, err)
	}
}

// Temp files and the user cache and config directories of the test and of its child processes stay inside the root.
func TestIsolate_TempFilesStayInside(t *testing.T) {
	root := isolatedRoot() + string(filepath.Separator)
	if tmp := os.TempDir(); !strings.HasPrefix(tmp+string(filepath.Separator), root) {
		t.Errorf("os.TempDir() = %q, want it inside %s", tmp, root)
	}
	for name, dir := range map[string]func() (string, error){"cache": os.UserCacheDir, "config": os.UserConfigDir} {
		if got, err := dir(); err != nil || !strings.HasPrefix(got+string(filepath.Separator), root) {
			t.Errorf("user %s directory = %q (err %v), want it inside %s", name, got, err, root)
		}
	}
	if mod := os.Getenv("GOMODCACHE"); mod == "" || strings.HasPrefix(mod, root) {
		t.Errorf("GOMODCACHE = %q, want the shared module cache outside %s", mod, root)
	}
	out, err := exec.Command("mktemp").Output()
	if err != nil {
		t.Fatalf("mktemp: %v", err)
	}
	if created := strings.TrimSpace(string(out)); !strings.HasPrefix(created, root) {
		t.Errorf("a child process made %q, want it inside %s", created, root)
	}
}

// Nested go commands keep the module cache: HOME no longer leads to it, and private modules cannot be downloaded.
func TestIsolate_GoModuleCacheSurvives(t *testing.T) {
	cmd := exec.Command(GoTool(), "list", "-mod=readonly", "-find", "github.com/akopichin/afm-engine/engine")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("private module lookup with isolated HOME and downloads disabled: %v\n%s", err, out)
	}
}

// A go first on PATH is not the toolchain that built the test.
func TestListDeps_IgnoresGoOnPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	deps := ListDeps(t, ".")
	if !slices.Contains(deps, "github.com/akopichin/afm/contracts/gitcmd") {
		t.Fatalf("deps of testenv = %v, want contracts/gitcmd among them", deps)
	}
}

// The helper must not trust the process environment: a hook's GIT_DIR would redirect it to another repository.
func TestGit_IgnoresAmbientGitVariables(t *testing.T) {
	other := t.TempDir()
	Git(t, other, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))

	repo := t.TempDir()
	Git(t, repo, "init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	Git(t, repo, "add", ".")
	Git(t, repo, "commit", "-q", "-m", "a")

	if got := Git(t, repo, "log", "--format=%s"); got != "a" {
		t.Fatalf("log of the test repository = %q, want the commit made in it", got)
	}
	if out, err := GitCommand(other, "rev-parse", "--verify", "HEAD").CombinedOutput(); err == nil {
		t.Fatalf("the ambient repository got a commit: %s", out)
	}
}

// The packages whose tests start processes: git, go, the test binary as a fake afm, agent or anchor.
var processStartingPackages = []string{
	"cmd/afm", "pkg/server", "pkg/server/workspace", "pkg/serve", "pkg/pipeline", "pkg/mcpserver", "pkg/runregistry",
	"pkg/schemacheck", "pkg/stagepack",
}

func TestProcessStartingPackagesAreIsolated(t *testing.T) {
	for _, pkg := range processStartingPackages {
		files, err := filepath.Glob(filepath.Join("..", "..", pkg, "*_test.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no test files (%v)", pkg, err)
		}
		isolated := false
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			isolated = isolated || strings.Contains(string(src), "func TestMain(") && strings.Contains(string(src), "testenv.Isolate()")
		}
		if !isolated {
			t.Errorf("%s: its TestMain must call testenv.Isolate", pkg)
		}
	}
}

// The isolated HOME sits in the temp root, so a temp root made inside a repository must not expose it to that
// repository.
func TestIsolate_HomeIsHiddenFromEnclosingRepository(t *testing.T) {
	repo := t.TempDir()
	Git(t, repo, "init", "-q")
	tmp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}

	report := isolateInChild(t, "TMPDIR="+tmp)

	if !strings.HasPrefix(report.Home, tmp+string(filepath.Separator)) {
		t.Fatalf("HOME = %q, want it inside the repository's %s", report.Home, tmp)
	}
	if report.GitFoundRepository {
		t.Fatalf("git found the enclosing repository %s from the isolated home", repo)
	}
}

// A user cache directory set before Isolate must not receive what tests write to their cache directory.
func TestIsolate_UserCacheIsNotTheOuterOne(t *testing.T) {
	outer := t.TempDir()

	report := isolateInChild(t, "XDG_CACHE_HOME="+outer)

	if entries, err := os.ReadDir(outer); err != nil || len(entries) != 0 {
		t.Errorf("the outer cache directory holds %v (err %v)", entries, err)
	}
	if !strings.HasPrefix(report.CacheDir, report.Home+string(filepath.Separator)) {
		t.Errorf("user cache directory = %q, want it inside HOME %q", report.CacheDir, report.Home)
	}
}

// The go command run before isolation must leave the user's home and config directory alone and keep the go
// env file they point to.
func TestIsolate_FirstGoCommandLeavesUserDirectoriesUntouched(t *testing.T) {
	userHome, userConfig := t.TempDir(), t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("XDG_CONFIG_HOME", userConfig)
	t.Setenv("GOENV", "")
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}

	report := isolateInChild(t)

	if entries, err := os.ReadDir(userHome); err != nil || len(entries) != 0 {
		t.Errorf("go env left %v (err %v) in the user home", entries, err)
	}
	if entries, err := os.ReadDir(userConfig); err != nil || len(entries) != 0 {
		t.Errorf("go env left %v (err %v) in the user config directory", entries, err)
	}
	if want := filepath.Join(configDir, "go", "env"); report.GoEnv != want {
		t.Errorf("GOENV = %q, want %q", report.GoEnv, want)
	}
}

// A temp root inside a repository (TMPDIR in a checkout) must not make a test directory part of that repository.
func TestGitCommand_StopsAtTempRoot(t *testing.T) {
	repo := t.TempDir()
	Git(t, repo, "init", "-q")
	tmp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	dir, err := os.MkdirTemp("", "inside-")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := GitCommand(dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		t.Fatalf("git found the enclosing repository %s from %s", out, dir)
	}
}
