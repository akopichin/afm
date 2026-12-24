package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/internal/budgetparity"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

func writeYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

const defaultCommand = "claude"

func TestDefaultConfig(t *testing.T) {
	cfg := config.Default()
	if cfg.Client.Command != defaultCommand {
		t.Errorf("default command: got %q want %q", cfg.Client.Command, "claude")
	}
	if cfg.Executor.IdleTimeout != 30*time.Minute {
		t.Errorf("default idle timeout: got %v", cfg.Executor.IdleTimeout)
	}
	if cfg.Executor.MaxParallel != 0 {
		t.Errorf("default max_parallel: got %d", cfg.Executor.MaxParallel)
	}
	if cfg.Executor.TruncateOutput != 0 {
		t.Errorf("default truncate_output: got %d", cfg.Executor.TruncateOutput)
	}
}

func TestClientConfig_IsClaudeBare(t *testing.T) {
	// nil (поле отсутствует) → bare ВЫКЛЮЧЕН: skills нужны по умолчанию.
	if (config.ClientConfig{}).IsClaudeBare() {
		t.Error("nil ClaudeBare should default to false")
	}
	tb := true
	if !(config.ClientConfig{ClaudeBare: &tb}).IsClaudeBare() {
		t.Error("ClaudeBare=true should be true")
	}
	fb := false
	if (config.ClientConfig{ClaudeBare: &fb}).IsClaudeBare() {
		t.Error("ClaudeBare=false should be false")
	}
}

func TestLoadProjectOverridesGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	writeYAML(t, globalDir, "config.yaml", `
client:
  command: claude
executor:
  idle_timeout: 10m
`)
	writeYAML(t, projectDir, "config.yaml", `
client:
  command: gemini
`)

	cfg, err := config.LoadFrom(globalDir, projectDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Client.Command != "gemini" {
		t.Errorf("project should override command: got %q", cfg.Client.Command)
	}
	if cfg.Executor.IdleTimeout != 10*time.Minute {
		t.Errorf("global idle_timeout should carry over: got %v", cfg.Executor.IdleTimeout)
	}
}

// The limit of the whole run follows max_parallel: none by default, the project over the global value.
func TestMaxParallelTotal(t *testing.T) {
	for name, tc := range map[string]struct {
		global, project string
		want            int
	}{
		"not set":                  {want: 0},
		"global only":              {global: "executor:\n  max_parallel_total: 4\n", want: 4},
		"project over global":      {global: "executor:\n  max_parallel_total: 4\n", project: "executor:\n  max_parallel_total: 2\n", want: 2},
		"apart from the other":     {global: "executor:\n  max_parallel: 3\n", want: 0},
		"project without the key":  {global: "executor:\n  max_parallel_total: 4\n", project: "executor:\n  max_parallel: 2\n", want: 4},
		"project lifts the global": {global: "executor:\n  max_parallel_total: 4\n", project: "executor:\n  max_parallel_total: 0\n", want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			globalDir, projectDir := t.TempDir(), t.TempDir()
			writeYAML(t, globalDir, "config.yaml", tc.global)
			writeYAML(t, projectDir, "config.yaml", tc.project)
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Executor.MaxParallelTotal != tc.want {
				t.Errorf("max_parallel_total = %d, want %d", cfg.Executor.MaxParallelTotal, tc.want)
			}
		})
	}
}

// A value that is no whole number of 0 or more is an error in either layer, not a run without a limit.
func TestMaxParallelTotal_WrongValueIsRejected(t *testing.T) {
	const limited = "executor:\n  max_parallel_total: 4\n"
	for _, wrong := range []string{"-1", "0.5", "-0.5", "null", "many"} {
		for name, layers := range map[string][2]string{
			"global":  {"executor:\n  max_parallel_total: " + wrong + "\n", limited},
			"project": {limited, "executor:\n  max_parallel_total: " + wrong + "\n"},
		} {
			t.Run(name+" "+wrong, func(t *testing.T) {
				globalDir, projectDir := t.TempDir(), t.TempDir()
				writeYAML(t, globalDir, "config.yaml", layers[0])
				writeYAML(t, projectDir, "config.yaml", layers[1])
				if _, err := config.LoadFrom(globalDir, projectDir); err == nil || !strings.Contains(err.Error(), name+" config") {
					t.Errorf("LoadFrom = %v, want an error of the %s layer", err, name)
				}
			})
		}
	}
}

func TestMaxParallelTotal_Schema(t *testing.T) {
	for doc, want := range map[string]bool{
		"executor:\n  max_parallel_total: 4\n":    true,
		"executor:\n  max_parallel_total: 0\n":    true,
		"executor:\n  max_parallel_total: -1\n":   false,
		"executor:\n  max_parallel_total: 0.5\n":  false,
		"executor:\n  max_parallel_total: null\n": false,
	} {
		if got := budgetparity.SchemaAccepts(t, configSchema, doc); got != want {
			t.Errorf("%q: schema accepts = %v, want %v", doc, got, want)
		}
	}
}

func TestTruncateOutputCarriesFromGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	writeYAML(t, globalDir, "config.yaml", `
executor:
  truncate_output: 50
`)
	writeYAML(t, projectDir, "config.yaml", `
client:
  command: gemini
`)

	cfg, err := config.LoadFrom(globalDir, projectDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Executor.TruncateOutput != 50 {
		t.Errorf("global truncate_output should carry over: got %d", cfg.Executor.TruncateOutput)
	}
}

func TestTruncateOutputProjectOverridesGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	writeYAML(t, globalDir, "config.yaml", `
executor:
  truncate_output: 50
`)
	writeYAML(t, projectDir, "config.yaml", `
executor:
  truncate_output: 200
`)

	cfg, err := config.LoadFrom(globalDir, projectDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Executor.TruncateOutput != 200 {
		t.Errorf("project truncate_output should override global: got %d", cfg.Executor.TruncateOutput)
	}
}

func TestLoadMissingFiles(t *testing.T) {
	cfg, err := config.LoadFrom("/nonexistent", "/also/nonexistent")
	if err != nil {
		t.Fatalf("missing config files should not error: %v", err)
	}
	if cfg.Client.Command != defaultCommand {
		t.Errorf("should fall back to defaults: got %q", cfg.Client.Command)
	}
}

func TestServerConfigDefaults(t *testing.T) {
	cfg := config.Default()
	if cfg.Server.GetPort() != 9876 {
		t.Errorf("default port: got %d, want 9876", cfg.Server.GetPort())
	}
	if cfg.Server.IsOpenBrowser() {
		t.Error("default open_browser should be false")
	}
}

func TestServerConfig_IsOpenBrowser(t *testing.T) {
	var s config.ServerConfig
	if s.IsOpenBrowser() {
		t.Error("nil OpenBrowser should default to false")
	}
	tb := true
	s.OpenBrowser = &tb
	if !s.IsOpenBrowser() {
		t.Error("OpenBrowser=true should return true")
	}
	fb := false
	s.OpenBrowser = &fb
	if s.IsOpenBrowser() {
		t.Error("OpenBrowser=false should return false")
	}
}

func TestConfig_IsAutoRecover(t *testing.T) {
	var c config.Config
	if !c.IsAutoRecover() {
		t.Error("nil AutoRecover should default to true")
	}
	tb := true
	c.AutoRecover = &tb
	if !c.IsAutoRecover() {
		t.Error("AutoRecover=true should return true")
	}
	fb := false
	c.AutoRecover = &fb
	if c.IsAutoRecover() {
		t.Error("AutoRecover=false should return false")
	}
}

func TestDefaultConfig_AutoRecoverTrue(t *testing.T) {
	cfg := config.Default()
	if !cfg.IsAutoRecover() {
		t.Error("Default() should have auto_recover=true")
	}
}

func TestAutoRecoverMerge_ProjectDisablesGlobalDefault(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "auto_recover: false\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IsAutoRecover() {
		t.Error("explicit auto_recover: false in project config should override the true default")
	}
}

func TestHooksMerge_KeyedByID(t *testing.T) {
	dir := t.TempDir()
	global := "hooks:\n  - id: a\n    events: all\n    command: /bin/ga\n  - id: b\n    events: [flow_started]\n    command: /bin/gb\n"
	project := "hooks:\n  - id: b\n    events: [flow_failed]\n    command: /bin/pb\n  - id: c\n    events: all\n    command: /bin/pc\n"
	if err := os.MkdirAll(filepath.Join(dir, "global"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "project"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "global", "config.yaml"), []byte(global), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project", "config.yaml"), []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadFrom(filepath.Join(dir, "global"), filepath.Join(dir, "project"))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if len(cfg.Hooks) != 3 {
		t.Fatalf("want 3 hooks, got %+v", cfg.Hooks)
	}
	byID := map[string]lifecyclehooks.Hook{}
	for _, h := range cfg.Hooks {
		byID[h.ID] = h
	}
	if byID["b"].Command != "/bin/pb" || byID["b"].Events.All {
		t.Fatalf("project must override global by id: %+v", byID["b"])
	}
	if byID["a"].Command != "/bin/ga" || byID["c"].Command != "/bin/pc" {
		t.Fatalf("other ids must survive: %+v", byID)
	}
}

func TestHooksMerge_ProjectOnly(t *testing.T) {
	dir := t.TempDir()
	proj := "hooks:\n  - id: solo\n    events: all\n    command: /bin/x\n"
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p", "config.yaml"), []byte(proj), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if len(cfg.Hooks) != 1 || cfg.Hooks[0].ID != "solo" {
		t.Fatalf("got %+v", cfg.Hooks)
	}
}

func TestHooksMerge_InvalidEventFails(t *testing.T) {
	dir := t.TempDir()
	proj := "hooks:\n  - id: bad\n    events: [stage_strted]\n    command: /bin/x\n"
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p", "config.yaml"), []byte(proj), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p")); err == nil {
		t.Fatal("unknown event name must fail config load")
	}
}

func TestAutoRecoverMerge_AbsentKeepsDefault(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "theme: goga\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IsAutoRecover() {
		t.Error("config without auto_recover key should keep the true default")
	}
}

func TestServerConfigOverride(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "server:\n  port: 8080\n  open_browser: false\n")

	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.GetPort() != 8080 {
		t.Errorf("port: got %d, want 8080", cfg.Server.GetPort())
	}
	if cfg.Server.IsOpenBrowser() {
		t.Error("open_browser should be false")
	}
}

func TestServerPortZeroDisablesServer(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "server:\n  port: 0\n")

	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.GetPort() != 0 {
		t.Errorf("port should be 0 when explicitly set: got %d", cfg.Server.GetPort())
	}
}

func TestDockerConfig_IsDockerEnabled(t *testing.T) {
	trueVal := true
	falseVal := false

	cases := []struct {
		name         string
		cfg          config.DockerConfig
		envUseDocker string
		envInDocker  string
		marker       bool // foreign-container marker file present on disk
		want         bool
	}{
		{"enabled=true", config.DockerConfig{Enabled: &trueVal}, "", "", false, true},
		{"enabled=false", config.DockerConfig{Enabled: &falseVal}, "", "", false, false},
		{"nil+env=1", config.DockerConfig{}, "1", "", false, true},
		{"nil+env=true", config.DockerConfig{}, "true", "", false, true},
		{"nil+env=", config.DockerConfig{}, "", "", false, false},
		{"in_docker overrides", config.DockerConfig{Enabled: &trueVal}, "", "1", false, false},
		{"explicit=true wins over AFM_IN_DOCKER=1 not", config.DockerConfig{Enabled: &trueVal}, "", "1", false, false},
		// Foreign container: marker file present, no AFM_IN_DOCKER. Auto-detect wins even over an explicit
		// docker.enabled: true / AFM_USE_DOCKER=1 — afm must not attempt a nested re-exec.
		{"marker overrides enabled=true", config.DockerConfig{Enabled: &trueVal}, "", "", true, false},
		{"marker overrides env=1", config.DockerConfig{}, "1", "", true, false},
		{"no marker, enabled=true → enabled", config.DockerConfig{Enabled: &trueVal}, "", "", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_USE_DOCKER", tc.envUseDocker)
			t.Setenv("AFM_IN_DOCKER", tc.envInDocker)
			config.SetContainerMarkerPresentForTest(t, tc.marker)
			if got := tc.cfg.IsDockerEnabled(); got != tc.want {
				t.Errorf("IsDockerEnabled()=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestInContainer(t *testing.T) {
	t.Run("AFM_IN_DOCKER=1 wins without touching marker", func(t *testing.T) {
		t.Setenv("AFM_IN_DOCKER", "1")
		// Marker stub returns false — env alone must be enough, proving
		// InContainer short-circuits before the disk check.
		config.SetContainerMarkerPresentForTest(t, false)
		if !config.InContainer() {
			t.Fatal("InContainer()=false, want true when AFM_IN_DOCKER=1")
		}
		if !config.ReExecedIntoContainer() {
			t.Fatal("ReExecedIntoContainer()=false, want true when AFM_IN_DOCKER=1")
		}
	})
	t.Run("foreign container: marker present, no env", func(t *testing.T) {
		t.Setenv("AFM_IN_DOCKER", "")
		config.SetContainerMarkerPresentForTest(t, true)
		if !config.InContainer() {
			t.Fatal("InContainer()=false, want true when marker present")
		}
		// A foreign container is NOT afm's own re-exec — transport is absent.
		if config.ReExecedIntoContainer() {
			t.Fatal("ReExecedIntoContainer()=true, want false in a foreign container")
		}
	})
	t.Run("host: no env, no marker", func(t *testing.T) {
		t.Setenv("AFM_IN_DOCKER", "")
		config.SetContainerMarkerPresentForTest(t, false)
		if config.InContainer() {
			t.Fatal("InContainer()=true, want false on a bare host")
		}
	})
}

func TestDefaultContainerMarkerPresent(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "dockerenv")
	config.SetContainerMarkerPathsForTest(t, []string{filepath.Join(dir, "absent"), marker})

	if config.ProbeContainerMarkersForTest() {
		t.Fatal("want false: no marker path exists yet")
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatalf("create marker: %v", err)
	}
	if !config.ProbeContainerMarkersForTest() {
		t.Fatal("want true: a marker path now exists")
	}
}

func TestDockerConfig_GetImage(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		t.Setenv("AFM_DOCKER_IMAGE", "")
		cfg := config.DockerConfig{}
		if cfg.GetImage() != "akopichin/afm:3" {
			t.Errorf("got %q, want akopichin/afm:latest", cfg.GetImage())
		}
	})
	t.Run("config override", func(t *testing.T) {
		t.Setenv("AFM_DOCKER_IMAGE", "")
		cfg := config.DockerConfig{Image: "myrepo/afm:v1"}
		if cfg.GetImage() != "myrepo/afm:v1" {
			t.Errorf("got %q", cfg.GetImage())
		}
	})
	t.Run("env override", func(t *testing.T) {
		t.Setenv("AFM_DOCKER_IMAGE", "local/afm:dev")
		cfg := config.DockerConfig{Image: "myrepo/afm:v1"}
		if cfg.GetImage() != "local/afm:dev" {
			t.Errorf("got %q", cfg.GetImage())
		}
	})
}

func TestLoadFrom_DockerConfig(t *testing.T) {
	dir := t.TempDir()
	trueVal := true
	writeYAML(t, dir, "config.yaml", `
docker:
  enabled: true
  image: test/afm:dev
  extra_mounts:
    - ~/.ai-free
    - /etc/extra
`)
	cfg, err := config.LoadFrom(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Docker.Enabled == nil || *cfg.Docker.Enabled != trueVal {
		t.Errorf("Docker.Enabled: got %v, want &true", cfg.Docker.Enabled)
	}
	if cfg.Docker.Image != "test/afm:dev" {
		t.Errorf("Docker.Image: got %q", cfg.Docker.Image)
	}
	wantMounts := []string{"~/.ai-free", "/etc/extra"}
	if len(cfg.Docker.ExtraMounts) != len(wantMounts) {
		t.Fatalf("Docker.ExtraMounts: got %v, want %v", cfg.Docker.ExtraMounts, wantMounts)
	}
	for i, w := range wantMounts {
		if cfg.Docker.ExtraMounts[i].Path != w {
			t.Errorf("Docker.ExtraMounts[%d].Path: got %q, want %q", i, cfg.Docker.ExtraMounts[i].Path, w)
		}
	}
	_ = trueVal
}

func TestLoadFrom_FileBrowserEnabledMergesAcrossLayers(t *testing.T) {
	cases := []struct {
		name        string
		globalYAML  string
		projectYAML string
		want        bool
	}{
		{
			name:        "both unset -> enabled (default on)",
			globalYAML:  ``,
			projectYAML: ``,
			want:        true,
		},
		{
			name: "global false, project unset -> disabled",
			globalYAML: `
docker:
  file_browser:
    enabled: false
`,
			projectYAML: ``,
			want:        false,
		},
		{
			name:       "global unset, project false -> disabled",
			globalYAML: ``,
			projectYAML: `
docker:
  file_browser:
    enabled: false
`,
			want: false,
		},
		{
			name: "global false, project true -> enabled (project overrides)",
			globalYAML: `
docker:
  file_browser:
    enabled: false
`,
			projectYAML: `
docker:
  file_browser:
    enabled: true
`,
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			globalDir := t.TempDir()
			projectDir := t.TempDir()
			if tc.globalYAML != "" {
				writeYAML(t, globalDir, "config.yaml", tc.globalYAML)
			}
			if tc.projectYAML != "" {
				writeYAML(t, projectDir, "config.yaml", tc.projectYAML)
			}
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Docker.FileBrowser.IsEnabled(); got != tc.want {
				t.Errorf("FileBrowser.IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExtraMounts_UnmarshalScalarAndObject(t *testing.T) {
	var dc config.DockerConfig
	yml := []byte(`
extra_mounts:
  - path: ../shared-contracts
    name: contracts
    browse: true
  - path: ~/.ai-free
    browse: false
  - ~/.legacy-agent
`)
	if err := yaml.Unmarshal(yml, &dc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := config.ExtraMounts{
		{Path: "../shared-contracts", Name: "contracts", Browse: true},
		{Path: "~/.ai-free", Browse: false},
		{Path: "~/.legacy-agent", Browse: false}, // legacy scalar → browse:false
	}
	if !reflect.DeepEqual(dc.ExtraMounts, want) {
		t.Fatalf("got %+v want %+v", dc.ExtraMounts, want)
	}
}

func TestFileBrowser_DefaultsEnabled(t *testing.T) {
	if !(config.DockerFileBrowserConfig{}).IsEnabled() {
		t.Fatal("nil Enabled should default to enabled")
	}
	f := false
	if (config.DockerFileBrowserConfig{Enabled: &f}).IsEnabled() {
		t.Fatal("explicit false must disable")
	}
	tr := true
	if !(config.DockerFileBrowserConfig{Enabled: &tr}).IsEnabled() {
		t.Fatal("explicit true must enable")
	}
}

func TestFileBrowser_EnvOverridesConfig(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		env     string // "" = не задавать
		enabled *bool
		want    bool
	}{
		{name: "env on overrides config off", env: "1", enabled: &f, want: true},
		{name: "env off overrides config on", env: "0", enabled: &tr, want: false},
		{name: "env true, config nil", env: "true", enabled: nil, want: true},
		{name: "env empty falls back to config", env: "", enabled: &tr, want: true},
		{name: "env unset, config off", env: "", enabled: &f, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("AFM_FILE_BROWSER", tc.env)
			}
			c := config.DockerFileBrowserConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccounting_DefaultsEnabled(t *testing.T) {
	if !(config.AccountingConfig{}).IsEnabled() {
		t.Fatal("nil Enabled should default to enabled")
	}
	f := false
	if (config.AccountingConfig{Enabled: &f}).IsEnabled() {
		t.Fatal("explicit false must disable")
	}
	tr := true
	if !(config.AccountingConfig{Enabled: &tr}).IsEnabled() {
		t.Fatal("explicit true must enable")
	}
}

func TestAccounting_EnvOverridesConfig(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		env     string // "" = не задавать
		enabled *bool
		want    bool
	}{
		{name: "env on overrides config off", env: "1", enabled: &f, want: true},
		{name: "env off overrides config on", env: "0", enabled: &tr, want: false},
		{name: "env true, config nil", env: "true", enabled: nil, want: true},
		{name: "env empty falls back to config", env: "", enabled: &tr, want: true},
		{name: "env unset, config off", env: "", enabled: &f, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("AFM_ACCOUNTING", tc.env)
			}
			c := config.AccountingConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadFrom_AccountingEnabledMergesAcrossLayers(t *testing.T) {
	cases := []struct {
		name        string
		globalYAML  string
		projectYAML string
		want        bool
	}{
		{
			name:        "both unset -> enabled (default on)",
			globalYAML:  ``,
			projectYAML: ``,
			want:        true,
		},
		{
			name: "global false, project unset -> disabled",
			globalYAML: `
accounting:
  enabled: false
`,
			projectYAML: ``,
			want:        false,
		},
		{
			name:       "global unset, project false -> disabled",
			globalYAML: ``,
			projectYAML: `
accounting:
  enabled: false
`,
			want: false,
		},
		{
			name: "global false, project true -> enabled (project overrides)",
			globalYAML: `
accounting:
  enabled: false
`,
			projectYAML: `
accounting:
  enabled: true
`,
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			globalDir := t.TempDir()
			projectDir := t.TempDir()
			if tc.globalYAML != "" {
				writeYAML(t, globalDir, "config.yaml", tc.globalYAML)
			}
			if tc.projectYAML != "" {
				writeYAML(t, projectDir, "config.yaml", tc.projectYAML)
			}
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Accounting.IsEnabled(); got != tc.want {
				t.Errorf("Accounting.IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccounting_ShowMoneyDefaultsFalse(t *testing.T) {
	if (config.AccountingConfig{}).ShowMoneyEnabled() {
		t.Fatal("nil ShowMoney should default to false (только токены)")
	}
	f := false
	if (config.AccountingConfig{ShowMoney: &f}).ShowMoneyEnabled() {
		t.Fatal("explicit false must keep money hidden")
	}
	tr := true
	if !(config.AccountingConfig{ShowMoney: &tr}).ShowMoneyEnabled() {
		t.Fatal("explicit true must show money")
	}
}

func TestAccounting_ShowMoneyEnvOverridesConfig(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name      string
		env       string // "" = не задавать
		showMoney *bool
		want      bool
	}{
		{name: "env on overrides config off", env: "1", showMoney: &f, want: true},
		{name: "env off overrides config on", env: "0", showMoney: &tr, want: false},
		{name: "env true, config nil", env: "true", showMoney: nil, want: true},
		{name: "env empty falls back to config", env: "", showMoney: &tr, want: true},
		{name: "env unset, config nil -> false", env: "", showMoney: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("AFM_ACCOUNTING_SHOW_MONEY", tc.env)
			}
			c := config.AccountingConfig{ShowMoney: tc.showMoney}
			if got := c.ShowMoneyEnabled(); got != tc.want {
				t.Errorf("ShowMoneyEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadFrom_AccountingShowMoneyMergesAcrossLayers(t *testing.T) {
	cases := []struct {
		name        string
		globalYAML  string
		projectYAML string
		want        bool
	}{
		{
			name:        "both unset -> hidden (default off)",
			globalYAML:  ``,
			projectYAML: ``,
			want:        false,
		},
		{
			name: "global true, project unset -> shown",
			globalYAML: `
accounting:
  show_money: true
`,
			projectYAML: ``,
			want:        true,
		},
		{
			name:       "global unset, project true -> shown",
			globalYAML: ``,
			projectYAML: `
accounting:
  show_money: true
`,
			want: true,
		},
		{
			name: "global true, project false -> hidden (project overrides)",
			globalYAML: `
accounting:
  show_money: true
`,
			projectYAML: `
accounting:
  show_money: false
`,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			globalDir := t.TempDir()
			projectDir := t.TempDir()
			if tc.globalYAML != "" {
				writeYAML(t, globalDir, "config.yaml", tc.globalYAML)
			}
			if tc.projectYAML != "" {
				writeYAML(t, projectDir, "config.yaml", tc.projectYAML)
			}
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Accounting.ShowMoneyEnabled(); got != tc.want {
				t.Errorf("Accounting.ShowMoneyEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExtraMounts_Validate(t *testing.T) {
	cases := []struct {
		name string
		in   config.ExtraMounts
		ok   bool
	}{
		{"ok", config.ExtraMounts{{Path: "a", Browse: true}, {Path: "b"}}, true},
		{"empty path", config.ExtraMounts{{Path: ""}}, false},
		{"browse empty path", config.ExtraMounts{{Path: "", Browse: true}}, false},
		{"dup", config.ExtraMounts{{Path: "a"}, {Path: "a", Browse: true}}, false},
	}
	for _, c := range cases {
		err := c.in.Validate()
		if (err == nil) != c.ok {
			t.Errorf("%s: got err=%v want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestThemeMerge(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "theme: goga\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "goga" {
		t.Errorf("theme: got %q, want %q", cfg.Theme, "goga")
	}
}

func TestThemeEmptyDoesNotOverride(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "theme: \"\"\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "" {
		t.Errorf("empty theme should stay empty: got %q", cfg.Theme)
	}
}

func TestSkinDirMerge(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "skin_dir: /tmp/my-skin\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SkinDir != "/tmp/my-skin" {
		t.Errorf("skin_dir: got %q, want %q", cfg.SkinDir, "/tmp/my-skin")
	}
}

func TestSkinDirEmptyDoesNotOverride(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "skin_dir: \"\"\n")
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SkinDir != "" {
		t.Errorf("empty skin_dir should stay empty: got %q", cfg.SkinDir)
	}
}

func TestSkillsDir_NearestLayerWins(t *testing.T) {
	global, project := t.TempDir(), t.TempDir()
	writeYAML(t, global, "config.yaml", "skills_dir: /global/skills\n")
	cfg, err := config.LoadFrom(global, project)
	if err != nil || cfg.SkillsDir != "/global/skills" {
		t.Fatalf("global only: %q, %v", cfg.SkillsDir, err)
	}
	writeYAML(t, project, "config.yaml", "skills_dir: ./project-skills\n")
	cfg, err = config.LoadFrom(global, project)
	if err != nil || cfg.SkillsDir != "./project-skills" {
		t.Fatalf("project replaces global as a whole: %q, %v", cfg.SkillsDir, err)
	}
	writeYAML(t, project, "config.yaml", "theme: graphite\n")
	cfg, err = config.LoadFrom(global, project)
	if err != nil || cfg.SkillsDir != "/global/skills" {
		t.Fatalf("absent project key keeps global: %q, %v", cfg.SkillsDir, err)
	}
}

func TestSkillsDir_InvalidValuesRejected(t *testing.T) {
	for name, body := range map[string]string{
		"empty":    "skills_dir: \"\"\n",
		"blank":    "skills_dir: \"  \"\n",
		"null":     "skills_dir: null\n",
		"bare key": "skills_dir:\n",
		"number":   "skills_dir: 5\n",
		"list":     "skills_dir: [a]\n",
		"tilde":    "skills_dir: ~/skills\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeYAML(t, dir, "config.yaml", body)
			if _, err := config.LoadFrom("", dir); err == nil || !strings.Contains(err.Error(), "skills_dir") {
				t.Fatalf("error = %v, want one mentioning skills_dir", err)
			}
		})
	}
}

func TestEffectiveTheme(t *testing.T) {
	cases := []struct {
		name  string
		theme string
		want  string
	}{
		{"empty", "", "graphite"},
		{"goga", "goga", "goga"},
		{"goga-upper", "GOGA", "goga"},
		{"goga-spaced", "  goga  ", "goga"},
		{"novacorps", "novacorps", "novacorps"},
		{"novacorps-upper", "Novacorps", "novacorps"},
		{"graphite", "graphite", "graphite"},
		{"coffee-legacy-alias", "coffee", "graphite"},
		{"unknown", "dark", "graphite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{Theme: tc.theme}
			if got := cfg.EffectiveTheme(); got != tc.want {
				t.Errorf("EffectiveTheme(%q)=%q, want %q", tc.theme, got, tc.want)
			}
		})
	}
}

func TestDockerAutoShim_ParseAndValidate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := `
docker:
  autoShim: true
  secrets_file: ~/.afm/secrets.env
  agents:
    glm51:
      model: glm-5.1
      url: https://api.z.ai/api/anthropic
      system_prompt: "file:~/.ai-free/claude-glm/system-prompt.md"
      auth:
        from: "file:~/.ai-free/claude-glm/token"
        to: "env:ANTHROPIC_AUTH_TOKEN"
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(dir, dir) // global=project=dir → один файл
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if !cfg.Docker.IsAutoShim() {
		t.Error("IsAutoShim: expected true")
	}
	r := cfg.Docker.Agents["glm51"]
	if r.Model != "glm-5.1" {
		t.Errorf("Model: got %q", r.Model)
	}
	if r.Auth.EnvVarName() != "ANTHROPIC_AUTH_TOKEN" {
		t.Errorf("EnvVarName: got %q", r.Auth.EnvVarName())
	}
	if cfg.Docker.SecretsFile != "~/.afm/secrets.env" {
		t.Errorf("SecretsFile: got %q", cfg.Docker.SecretsFile)
	}
	if err := cfg.Docker.ValidateAgents(); err != nil {
		t.Errorf("ValidateAgents: %v", err)
	}
}

func TestDockerAutoShim_ValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string
	}{
		{"missing model", config.AgentRecipe{Auth: config.RecipeAuth{To: "env:ANTHROPIC_AUTH_TOKEN"}}, "model is required"},
		{"auth.to not env", config.AgentRecipe{Model: "m", Auth: config.RecipeAuth{To: "ANTHROPIC_AUTH_TOKEN"}}, "must be an env:"},
		{"auth.to not in list", config.AgentRecipe{Model: "m", Auth: config.RecipeAuth{To: "env:RANDOM"}}, "not one of"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.recipe.Validate()
			if err == nil || !strings.Contains(err.Error(), c.errSub) {
				t.Errorf("Validate(): got %v, want substring %q", err, c.errSub)
			}
		})
	}
}

func TestAgentRecipe_OpenAIType(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name: "valid openai recipe",
			recipe: config.AgentRecipe{
				Type:  "openai",
				Model: "claude-sonnet-4-5",
				URL:   "https://api2.cursor.sh/v1",
				Auth:  config.RecipeAuth{From: "env:CURSOR_TOKEN", To: "env:OPENAI_API_KEY"},
			},
		},
		{
			name: "openai: missing model",
			recipe: config.AgentRecipe{
				Type: "openai",
				URL:  "https://api2.cursor.sh/v1",
				Auth: config.RecipeAuth{From: "env:CURSOR_TOKEN", To: "env:OPENAI_API_KEY"},
			},
			errSub: "model is required",
		},
		{
			name: "openai: missing url",
			recipe: config.AgentRecipe{
				Type:  "openai",
				Model: "gpt-4o",
				Auth:  config.RecipeAuth{From: "env:OPENAI_KEY", To: "env:OPENAI_API_KEY"},
			},
			errSub: "url is required",
		},
		{
			name: "openai: auth.to not env:",
			recipe: config.AgentRecipe{
				Type:  "openai",
				Model: "gpt-4o",
				URL:   "https://api.openai.com/v1",
				Auth:  config.RecipeAuth{From: "env:KEY", To: "OPENAI_API_KEY"},
			},
			errSub: "must be an env:",
		},
		{
			name: "openai: any env: var allowed (not restricted to ClaudeAuthEnvVars)",
			recipe: config.AgentRecipe{
				Type:  "openai",
				Model: "gpt-4o",
				URL:   "https://api.openai.com/v1",
				Auth:  config.RecipeAuth{From: "env:MY_CUSTOM_KEY", To: "env:MY_TARGET_KEY"},
			},
			// env: любой — ошибки нет
		},
		{
			name: "claude type (empty): OPENAI_API_KEY still rejected",
			recipe: config.AgentRecipe{
				Model: "glm-5.1",
				Auth:  config.RecipeAuth{From: "env:TOKEN", To: "env:OPENAI_API_KEY"},
			},
			errSub: "not one of",
		},
		{
			name: "unknown type (typo openapi) rejected by allow-list",
			recipe: config.AgentRecipe{
				Type:  "openapi", // распространённая опечатка для "openai"
				Model: "gpt-4o",
				URL:   "https://api.openai.com/v1",
				Auth:  config.RecipeAuth{From: "env:KEY", To: "env:OPENAI_API_KEY"},
			},
			errSub: "type must be",
		},
		{
			name: "explicit claude type allowed",
			recipe: config.AgentRecipe{
				Type:  "claude",
				Model: "glm-5.1",
				Auth:  config.RecipeAuth{From: "env:TOKEN", To: "env:ANTHROPIC_API_KEY"},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.recipe.Validate()
			if c.errSub == "" {
				if err != nil {
					t.Errorf("Validate(): unexpected error: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), c.errSub) {
					t.Errorf("Validate(): got %v, want substring %q", err, c.errSub)
				}
			}
		})
	}
}

func TestAgentRecipe_OpenAIAgentType(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name: "valid openai-agent recipe",
			recipe: config.AgentRecipe{
				Type:  "openai-agent",
				Model: "qwen3-max",
				URL:   "https://idealab.alibaba-inc.com/api/openai/v1",
				Auth:  config.RecipeAuth{From: "env:IDEALAB_TOKEN", To: "env:OPENAI_API_KEY"},
			},
		},
		{
			name: "valid openai-agent recipe with max_turns",
			recipe: config.AgentRecipe{
				Type:     "openai-agent",
				Model:    "qwen3-max",
				URL:      "https://idealab.alibaba-inc.com/api/openai/v1",
				Auth:     config.RecipeAuth{From: "env:IDEALAB_TOKEN", To: "env:OPENAI_API_KEY"},
				MaxTurns: 10,
			},
		},
		{
			name: "openai-agent: missing model",
			recipe: config.AgentRecipe{
				Type: "openai-agent",
				URL:  "https://idealab.alibaba-inc.com/api/openai/v1",
				Auth: config.RecipeAuth{From: "env:IDEALAB_TOKEN", To: "env:OPENAI_API_KEY"},
			},
			errSub: "model is required",
		},
		{
			name: "openai-agent: missing url",
			recipe: config.AgentRecipe{
				Type:  "openai-agent",
				Model: "qwen3-max",
				Auth:  config.RecipeAuth{From: "env:IDEALAB_TOKEN", To: "env:OPENAI_API_KEY"},
			},
			errSub: "url is required",
		},
		{
			name: "openai-agent: auth.to not env:",
			recipe: config.AgentRecipe{
				Type:  "openai-agent",
				Model: "qwen3-max",
				URL:   "https://idealab.alibaba-inc.com/api/openai/v1",
				Auth:  config.RecipeAuth{From: "env:IDEALAB_TOKEN", To: "OPENAI_API_KEY"},
			},
			errSub: "must be an env:",
		},
		{
			name: "openai-agent: any env: var allowed (not restricted to ClaudeAuthEnvVars)",
			recipe: config.AgentRecipe{
				Type:  "openai-agent",
				Model: "qwen3-max",
				URL:   "https://idealab.alibaba-inc.com/api/openai/v1",
				Auth:  config.RecipeAuth{From: "env:MY_CUSTOM_KEY", To: "env:MY_TARGET_KEY"},
			},
			// env: любой — ошибки нет
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.recipe.Validate()
			if c.errSub == "" {
				if err != nil {
					t.Errorf("Validate(): unexpected error: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), c.errSub) {
					t.Errorf("Validate(): got %v, want substring %q", err, c.errSub)
				}
			}
		})
	}
}

func TestAgentRecipe_CursorType(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name: "valid cursor recipe",
			recipe: config.AgentRecipe{
				Type:  "cursor",
				Model: "auto",
				URL:   "https://api.cursor.com/v1",
				Auth:  config.RecipeAuth{From: "file:~/.ai-free/claude-glm/token-cursor", To: "env:CURSOR_API_KEY"},
			},
		},
		{
			name: "cursor: missing model",
			recipe: config.AgentRecipe{
				Type: "cursor",
				URL:  "https://api.cursor.com/v1",
				Auth: config.RecipeAuth{From: "file:t", To: "env:CURSOR_API_KEY"},
			},
			errSub: "model is required",
		},
		{
			// cursor-agent — локальный CLI: url не нужен (старые рецепты Cloud Agents API с url остаются валидными).
			name: "cursor: url is optional",
			recipe: config.AgentRecipe{
				Type:  "cursor",
				Model: "auto",
				Auth:  config.RecipeAuth{From: "file:t", To: "env:CURSOR_API_KEY"},
			},
		},
		{
			name: "cursor: any env: var allowed (not restricted to ClaudeAuthEnvVars)",
			recipe: config.AgentRecipe{
				Type:  "cursor",
				Model: "auto",
				URL:   "https://api.cursor.com/v1",
				Auth:  config.RecipeAuth{From: "env:MY_KEY", To: "env:MY_CURSOR_KEY"},
			},
			// env: любой — ошибки нет
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.recipe.Validate()
			if c.errSub == "" {
				if err != nil {
					t.Errorf("Validate(): unexpected error: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), c.errSub) {
					t.Errorf("Validate(): got %v, want substring %q", err, c.errSub)
				}
			}
		})
	}
}

func TestAgentRecipe_CodexType(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name:   "valid codex recipe, no auth, no model",
			recipe: config.AgentRecipe{Type: "codex"},
		},
		{
			name:   "valid codex recipe with model",
			recipe: config.AgentRecipe{Type: "codex", Model: "gpt-5.1-codex"},
		},
		{
			name:   "codex: auth optional but validated if present",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:OPENAI_API_KEY", To: "env:OPENAI_API_KEY"}},
		},
		{
			name:   "codex: auth.to must be env: if present",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:X", To: "OPENAI_API_KEY"}},
			errSub: "auth.to must be an env: reference",
		},
		{
			name:   "codex: url not required",
			recipe: config.AgentRecipe{Type: "codex", Model: "gpt-5.1-codex"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.recipe.Validate()
			if c.errSub == "" {
				if err != nil {
					t.Errorf("Validate(): unexpected error: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), c.errSub) {
					t.Errorf("Validate(): got %v, want substring %q", err, c.errSub)
				}
			}
		})
	}
}

func TestAgentRecipe_ClaudeType(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name: "empty Type behaves as claude",
			recipe: config.AgentRecipe{
				Type:  "",
				Model: "claude-sonnet-4-5",
				Auth:  config.RecipeAuth{From: "env:TOKEN", To: "env:CLAUDE_CODE_OAUTH_TOKEN"},
			},
		},
		{
			name: "explicit ClaudeCommand as Type behaves the same as empty",
			recipe: config.AgentRecipe{
				Type:  config.ClaudeCommand,
				Model: "claude-sonnet-4-5",
				Auth:  config.RecipeAuth{From: "env:TOKEN", To: "env:CLAUDE_CODE_OAUTH_TOKEN"},
			},
		},
		{
			name: "claude: auth.to restricted to ClaudeAuthEnvVars (unlike openai/cursor)",
			recipe: config.AgentRecipe{
				Type:  config.ClaudeCommand,
				Model: "claude-sonnet-4-5",
				Auth:  config.RecipeAuth{From: "env:TOKEN", To: "env:SOME_OTHER_VAR"},
			},
			errSub: "is not one of",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.recipe.Validate()
			if tc.errSub == "" {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.errSub) {
				t.Errorf("Validate() = %v, want error containing %q", err, tc.errSub)
			}
		})
	}
}

func TestAgentRecipe_RejectsReservedAuthTargets(t *testing.T) {
	cases := []struct {
		name   string
		recipe config.AgentRecipe
		errSub string // пустая строка → ожидаем PASS
	}{
		{
			name:   "codex: auth.to targeting CODEX_VERIFY is rejected",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:X", To: "env:CODEX_VERIFY"}},
			errSub: "reserved",
		},
		{
			name:   "codex: auth.to targeting CODEX_VERIFY is rejected regardless of case",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:X", To: "env:codex_verify"}},
			errSub: "reserved",
		},
		{
			name:   "codex: auth.to targeting AFM_* is rejected",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:X", To: "env:AFM_FOO"}},
			errSub: "reserved",
		},
		{
			name:   "codex: normal auth.to still passes",
			recipe: config.AgentRecipe{Type: "codex", Auth: config.RecipeAuth{From: "env:X", To: "env:OPENAI_API_KEY"}},
		},
		{
			name: "openai: auth.to targeting AFM_* is rejected",
			recipe: config.AgentRecipe{
				Type: "openai", Model: "gpt-4o", URL: "https://api.openai.com/v1",
				Auth: config.RecipeAuth{From: "env:KEY", To: "env:AFM_SECRET_FOO"},
			},
			errSub: "reserved",
		},
		{
			name: "openai: normal auth.to still passes",
			recipe: config.AgentRecipe{
				Type: "openai", Model: "gpt-4o", URL: "https://api.openai.com/v1",
				Auth: config.RecipeAuth{From: "env:KEY", To: "env:OPENAI_API_KEY"},
			},
		},
		{
			name: "cursor: auth.to targeting CODEX_VERIFY is rejected",
			recipe: config.AgentRecipe{
				Type: "cursor", Model: "auto", URL: "https://api.cursor.com/v1",
				Auth: config.RecipeAuth{From: "env:KEY", To: "env:CODEX_VERIFY"},
			},
			errSub: "reserved",
		},
		{
			name: "claude: auth.to targeting AFM_* is rejected before the ClaudeAuthEnvVars allow-list check",
			recipe: config.AgentRecipe{
				Type: config.ClaudeCommand, Model: "claude-sonnet-4-5",
				Auth: config.RecipeAuth{From: "env:KEY", To: "env:AFM_RUN_ID"},
			},
			errSub: "reserved",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.recipe.Validate()
			if tc.errSub == "" {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.errSub) {
				t.Errorf("Validate() = %v, want error containing %q", err, tc.errSub)
			}
		})
	}
}

func TestDockerAutoShim_ParseOpenAIType(t *testing.T) {
	dir := t.TempDir()
	cfgYAML := `
docker:
  autoShim: true
  agents:
    cursor:
      type: openai
      model: claude-sonnet-4-5
      url: https://api2.cursor.sh/v1
      auth:
        from: "env:CURSOR_TOKEN"
        to: "env:OPENAI_API_KEY"
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(dir, dir)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	r := cfg.Docker.Agents["cursor"]
	if r.Type != "openai" {
		t.Errorf("Type: got %q, want %q", r.Type, "openai")
	}
	if r.Auth.EnvVarName() != "OPENAI_API_KEY" {
		t.Errorf("EnvVarName: got %q", r.Auth.EnvVarName())
	}
	if err := cfg.Docker.ValidateAgents(); err != nil {
		t.Errorf("ValidateAgents: %v", err)
	}
}

func TestPricingConfig_ParseModelsAndChannels(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", `
pricing:
  models:
    glm-5.3:
      input: 1.40
      cache_read: 0.26
      cache_write_5m: 0
      output: 4.40
  channels:
    codex:
      gpt-5.6-sol:
        input: 4.00
        output: 20.00
`)
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	rc, ok := cfg.Pricing.Models["glm-5.3"]
	if !ok {
		t.Fatal("pricing.models.glm-5.3 missing")
	}
	if rc.Input == nil || *rc.Input != 1.40 {
		t.Errorf("Input: got %v", rc.Input)
	}
	if rc.CacheWrite5m == nil || *rc.CacheWrite5m != 0 {
		t.Errorf("CacheWrite5m: explicit 0 should survive as a non-nil pointer, got %v", rc.CacheWrite5m)
	}
	if rc.CacheWrite1h != nil {
		t.Errorf("CacheWrite1h: absent field should stay nil, got %v", *rc.CacheWrite1h)
	}
	if rc.CacheWrite != nil {
		t.Errorf("CacheWrite: absent field should stay nil, got %v", *rc.CacheWrite)
	}

	crc, ok := cfg.Pricing.Channels["codex"]["gpt-5.6-sol"]
	if !ok {
		t.Fatal("pricing.channels.codex.gpt-5.6-sol missing")
	}
	if crc.Input == nil || *crc.Input != 4.00 {
		t.Errorf("channel Input: got %v", crc.Input)
	}
	if crc.Output == nil || *crc.Output != 20.00 {
		t.Errorf("channel Output: got %v", crc.Output)
	}
	if crc.CacheRead != nil {
		t.Errorf("channel CacheRead: absent should stay nil, got %v", *crc.CacheRead)
	}
}

func TestPricingConfig_NegativeRateRejected(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", `
pricing:
  models:
    bad-model:
      input: -1.0
`)
	_, err := config.LoadFrom("", dir)
	if err == nil {
		t.Fatal("expected error for negative rate")
	}
	if !strings.Contains(err.Error(), "must not be negative") {
		t.Errorf("error should mention negative rate: %v", err)
	}
}

func TestPricingConfig_NegativeChannelRateRejected(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", `
pricing:
  channels:
    codex:
      bad-model:
        output: -5.0
`)
	_, err := config.LoadFrom("", dir)
	if err == nil {
		t.Fatal("expected error for negative channel rate")
	}
	if !strings.Contains(err.Error(), "must not be negative") {
		t.Errorf("error should mention negative rate: %v", err)
	}
}

func TestPricingConfig_ExplicitZeroAllowed(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", `
pricing:
  models:
    free-model:
      input: 0
      output: 0
`)
	cfg, err := config.LoadFrom("", dir)
	if err != nil {
		t.Fatalf("explicit 0 rate should be valid: %v", err)
	}
	rc := cfg.Pricing.Models["free-model"]
	if rc.Input == nil || *rc.Input != 0 {
		t.Errorf("Input: got %v, want explicit 0", rc.Input)
	}
}

func TestPricingConfig_UnparseableRateRejected(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", `
pricing:
  models:
    bad-model:
      input: "not-a-number"
`)
	_, err := config.LoadFrom("", dir)
	if err == nil {
		t.Fatal("expected error for unparseable rate")
	}
}

func TestPricingConfig_MergeProjectOverridesGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	writeYAML(t, globalDir, "config.yaml", `
pricing:
  models:
    glm-5.3:
      input: 1.00
      output: 2.00
    shared-model:
      input: 9.00
  channels:
    codex:
      gpt-5.6-sol:
        input: 4.00
`)
	writeYAML(t, projectDir, "config.yaml", `
pricing:
  models:
    glm-5.3:
      input: 5.00
      output: 6.00
`)
	cfg, err := config.LoadFrom(globalDir, projectDir)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	rc := cfg.Pricing.Models["glm-5.3"]
	if rc.Input == nil || *rc.Input != 5.00 {
		t.Errorf("project should override glm-5.3 input: got %v", rc.Input)
	}
	if rc.Output == nil || *rc.Output != 6.00 {
		t.Errorf("project should override glm-5.3 output: got %v", rc.Output)
	}
	if _, ok := cfg.Pricing.Models["shared-model"]; !ok {
		t.Error("global-only model should survive merge")
	}
	if _, ok := cfg.Pricing.Channels["codex"]["gpt-5.6-sol"]; !ok {
		t.Error("global-only channel entry should survive merge when project doesn't touch channels")
	}
}

func TestDockerAutoShim_MergeLayers(t *testing.T) {
	global := t.TempDir()
	project := t.TempDir()
	_ = os.WriteFile(filepath.Join(global, "config.yaml"), []byte("docker:\n  agents:\n    glm51:\n      model: glm-5.1\n      auth: {to: \"env:ANTHROPIC_AUTH_TOKEN\"}\n"), 0644)
	_ = os.WriteFile(filepath.Join(project, "config.yaml"), []byte("docker:\n  agents:\n    glm52:\n      model: glm-5.2\n      auth: {to: \"env:ANTHROPIC_AUTH_TOKEN\"}\n"), 0644)
	cfg, err := config.LoadFrom(global, project)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if _, ok := cfg.Docker.Agents["glm51"]; !ok {
		t.Error("merge: glm51 from global layer missing")
	}
	if _, ok := cfg.Docker.Agents["glm52"]; !ok {
		t.Error("merge: glm52 from project layer missing")
	}
	if len(cfg.Docker.Agents) != 2 {
		t.Errorf("merge: expected 2 agents, got %d", len(cfg.Docker.Agents))
	}
}

func TestVerify_ResolvedMaxFailuresDefault(t *testing.T) {
	var v config.VerifyConfig // nil MaxFailures
	if got := v.ResolvedMaxFailures(); got != 1 {
		t.Errorf("ResolvedMaxFailures() = %d, want 1 (default)", got)
	}
}

func TestVerify_ResolvedMaxFailuresExplicit(t *testing.T) {
	n := 3
	v := config.VerifyConfig{MaxFailures: &n}
	if got := v.ResolvedMaxFailures(); got != 3 {
		t.Errorf("ResolvedMaxFailures() = %d, want 3", got)
	}
	zero := 0
	v = config.VerifyConfig{MaxFailures: &zero}
	if got := v.ResolvedMaxFailures(); got != 0 {
		t.Errorf("ResolvedMaxFailures() = %d, want 0 (explicit)", got)
	}
}

func TestVerifyMaxFailuresMerge_ProjectOverGlobal(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(dir, "g"), "config.yaml", "verify:\n  max_failures: 3\n")
	writeYAML(t, filepath.Join(dir, "p"), "config.yaml", "verify:\n  max_failures: 5\n")
	cfg, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Verify.ResolvedMaxFailures(); got != 5 {
		t.Errorf("ResolvedMaxFailures() = %d, want 5 (project overrides global)", got)
	}
}

// TestVerifyMaxFailuresMerge_ProjectZeroOverGlobal — явный 0 в проектном слое
// должен перекрыть глобальные 3 (указатель + != nil, а не int + != 0).
func TestVerifyMaxFailuresMerge_ProjectZeroOverGlobal(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(dir, "g"), "config.yaml", "verify:\n  max_failures: 3\n")
	writeYAML(t, filepath.Join(dir, "p"), "config.yaml", "verify:\n  max_failures: 0\n")
	cfg, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Verify.ResolvedMaxFailures(); got != 0 {
		t.Errorf("ResolvedMaxFailures() = %d, want 0 (explicit project 0 overrides global 3)", got)
	}
}

func TestVerifyMaxFailures_NegativeRejected(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "verify:\n  max_failures: -1\n")
	_, err := config.LoadFrom("", dir)
	if err == nil {
		t.Fatal("expected LoadFrom to reject a negative verify.max_failures")
	}
	if !strings.Contains(err.Error(), "verify.max_failures") {
		t.Errorf("error = %q, want it to name verify.max_failures", err.Error())
	}
}

// TestVerify_ResolvedReviewPatienceDefault — nil → 0 (disabled, today's behavior).
func TestVerify_ResolvedReviewPatienceDefault(t *testing.T) {
	var v config.VerifyConfig // nil ReviewPatience
	if got := v.ResolvedReviewPatience(); got != 0 {
		t.Errorf("ResolvedReviewPatience() = %d, want 0 (default disabled)", got)
	}
}

// TestVerify_ResolvedReviewPatienceExplicit — явное значение (включая 0) берётся как есть.
func TestVerify_ResolvedReviewPatienceExplicit(t *testing.T) {
	n := 2
	v := config.VerifyConfig{ReviewPatience: &n}
	if got := v.ResolvedReviewPatience(); got != 2 {
		t.Errorf("ResolvedReviewPatience() = %d, want 2", got)
	}
	zero := 0
	v = config.VerifyConfig{ReviewPatience: &zero}
	if got := v.ResolvedReviewPatience(); got != 0 {
		t.Errorf("ResolvedReviewPatience() = %d, want 0 (explicit)", got)
	}
}

// TestVerifyReviewPatienceMerge_ProjectOverGlobal — проектный слой переопределяет глобальный.
func TestVerifyReviewPatienceMerge_ProjectOverGlobal(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(dir, "g"), "config.yaml", "verify:\n  review_patience: 2\n")
	writeYAML(t, filepath.Join(dir, "p"), "config.yaml", "verify:\n  review_patience: 5\n")
	cfg, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Verify.ResolvedReviewPatience(); got != 5 {
		t.Errorf("ResolvedReviewPatience() = %d, want 5 (project overrides global)", got)
	}
}

// TestVerifyReviewPatience_NegativeRejected — отрицательное значение отвергается.
func TestVerifyReviewPatience_NegativeRejected(t *testing.T) {
	dir := t.TempDir()
	writeYAML(t, dir, "config.yaml", "verify:\n  review_patience: -1\n")
	_, err := config.LoadFrom("", dir)
	if err == nil {
		t.Fatal("expected LoadFrom to reject a negative verify.review_patience")
	}
	if !strings.Contains(err.Error(), "verify.review_patience") {
		t.Errorf("error = %q, want it to name verify.review_patience", err.Error())
	}
}

// TestVerify_ResolvedFreshCorrectionDefault — nil → true (fresh session on correction).
func TestVerify_ResolvedFreshCorrectionDefault(t *testing.T) {
	var v config.VerifyConfig // nil FreshCorrection
	if got := v.ResolvedFreshCorrection(); !got {
		t.Errorf("ResolvedFreshCorrection() = %v, want true (default)", got)
	}
}

// TestVerify_ResolvedFreshCorrectionExplicitFalse — явный false отключает fresh-session.
func TestVerify_ResolvedFreshCorrectionExplicitFalse(t *testing.T) {
	f := false
	v := config.VerifyConfig{FreshCorrection: &f}
	if got := v.ResolvedFreshCorrection(); got {
		t.Errorf("ResolvedFreshCorrection() = %v, want false (explicit)", got)
	}
}

// TestVerifyFreshCorrectionMerge_ProjectOverGlobal — явный false в проектном слое
// должен перекрыть глобальные true (указатель + != nil, а не bool + zero-value).
func TestVerifyFreshCorrectionMerge_ProjectOverGlobal(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "g"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(dir, "g"), "config.yaml", "verify:\n  fresh_correction: true\n")
	writeYAML(t, filepath.Join(dir, "p"), "config.yaml", "verify:\n  fresh_correction: false\n")
	cfg, err := config.LoadFrom(filepath.Join(dir, "g"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Verify.ResolvedFreshCorrection(); got {
		t.Errorf("ResolvedFreshCorrection() = %v, want false (explicit project false overrides global true)", got)
	}
}

func TestSideAgent_IsEnabled_Default(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		enabled *bool
		want    bool
	}{
		{name: "nil defaults ON", enabled: nil, want: true},
		{name: "explicit false", enabled: &f, want: false},
		{name: "explicit true", enabled: &tr, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_SIDEAGENT", "") // treated as unset (envBool: empty => not set)
			c := config.SideAgentConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSideAgent_EnvOverridesConfig(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		env     string // "" = не задавать (unset)
		enabled *bool
		want    bool
	}{
		{name: "env off overrides config on", env: "0", enabled: &tr, want: false},
		{name: "env off overrides config nil", env: "0", enabled: nil, want: false},
		{name: "env on overrides config off", env: "1", enabled: &f, want: true},
		{name: "env true, config off", env: "true", enabled: &f, want: true},
		{name: "env false, config nil", env: "false", enabled: nil, want: false},
		{name: "env unset falls back to config off", env: "", enabled: &f, want: false},
		{name: "env unset falls back to config nil (default ON)", env: "", enabled: nil, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_SIDEAGENT", tc.env)
			c := config.SideAgentConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSideAgent_ProjectOverridesGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	writeYAML(t, globalDir, "config.yaml", "side_agent:\n  enabled: true\n")
	writeYAML(t, projectDir, "config.yaml", "side_agent:\n  enabled: false\n")
	cfg, err := config.LoadFrom(globalDir, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SideAgent.Enabled == nil || *cfg.SideAgent.Enabled {
		t.Errorf("project side_agent.enabled: false should override global true, got %v", cfg.SideAgent.Enabled)
	}
}

// TestAddStage_Resolution — add_stage.enabled: env AFM_ADD_STAGE > project > global > ON by default.
// Слои проходят через LoadFrom, чтобы проверить и merge (явный false не теряется), и IsEnabled.
func TestAddStage_Resolution(t *testing.T) {
	const enabledTrue = "add_stage:\n  enabled: true\n"
	const enabledFalse = "add_stage:\n  enabled: false\n"
	cases := []struct {
		name    string
		global  string
		project string
		env     string // "" = не задан (envBool: пусто => не переопределяет)
		want    bool
	}{
		{name: "absent defaults ON", want: true},
		{name: "global false inherited when project omits", global: enabledFalse, want: false},
		{name: "global true", global: enabledTrue, want: true},
		{name: "project true over global false", global: enabledFalse, project: enabledTrue, want: true},
		{name: "project false over global true", global: enabledTrue, project: enabledFalse, want: false},
		{name: "project false alone", project: enabledFalse, want: false},
		{name: "env 0 over config true", global: enabledTrue, project: enabledTrue, env: "0", want: false},
		{name: "env 1 over config false", global: enabledFalse, project: enabledFalse, env: "1", want: true},
		{name: "env false over default", env: "false", want: false},
		{name: "env yes disables", env: "yes", want: false},
		{name: "empty env does not override config", project: enabledFalse, env: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			globalDir := t.TempDir()
			projectDir := t.TempDir()
			if tc.global != "" {
				writeYAML(t, globalDir, "config.yaml", tc.global)
			}
			if tc.project != "" {
				writeYAML(t, projectDir, "config.yaml", tc.project)
			}
			t.Setenv("AFM_ADD_STAGE", tc.env)
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.AddStage.IsEnabled(); got != tc.want {
				t.Errorf("AddStage.IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestWorktrees_DefaultsDisabled — в отличие от SideAgent (default ON), nil
// Worktrees.Enabled должен давать IsEnabled() == false. Это инверсия дефолта —
// самое вероятное место для опечатки.
func TestWorktrees_DefaultsDisabled(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		enabled *bool
		want    bool
	}{
		{name: "nil defaults OFF", enabled: nil, want: false},
		{name: "explicit false", enabled: &f, want: false},
		{name: "explicit true", enabled: &tr, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_WORKTREES", "") // treated as unset (envBool: empty => not set)
			c := config.WorktreesConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorktrees_EnvOverridesConfig(t *testing.T) {
	tr, f := true, false
	cases := []struct {
		name    string
		env     string // "" = не задавать (unset)
		enabled *bool
		want    bool
	}{
		{name: "env off overrides config on", env: "0", enabled: &tr, want: false},
		{name: "env off overrides config nil", env: "0", enabled: nil, want: false},
		{name: "env on overrides config off", env: "1", enabled: &f, want: true},
		{name: "env true, config off", env: "true", enabled: &f, want: true},
		{name: "env false, config nil", env: "false", enabled: nil, want: false},
		{name: "env unset falls back to config off", env: "", enabled: &f, want: false},
		{name: "env unset falls back to config nil (default OFF)", env: "", enabled: nil, want: false},
		{name: "env unset falls back to config on", env: "", enabled: &tr, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_WORKTREES", tc.env)
			c := config.WorktreesConfig{Enabled: tc.enabled}
			if got := c.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLoadFrom_WorktreesMergesAcrossLayers — модель
// TestLoadFrom_FileBrowserEnabledMergesAcrossLayers, но с инвертированным
// дефолтом (both unset -> disabled). Ловит забытую ветку в mergeFile.
func TestLoadFrom_WorktreesMergesAcrossLayers(t *testing.T) {
	cases := []struct {
		name        string
		globalYAML  string
		projectYAML string
		want        bool
	}{
		{
			name:        "both unset -> disabled (default off)",
			globalYAML:  ``,
			projectYAML: ``,
			want:        false,
		},
		{
			name: "global true, project unset -> enabled",
			globalYAML: `
worktrees:
  enabled: true
`,
			projectYAML: ``,
			want:        true,
		},
		{
			name:       "global unset, project true -> enabled",
			globalYAML: ``,
			projectYAML: `
worktrees:
  enabled: true
`,
			want: true,
		},
		{
			name: "global true, project false -> disabled (project overrides)",
			globalYAML: `
worktrees:
  enabled: true
`,
			projectYAML: `
worktrees:
  enabled: false
`,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AFM_WORKTREES", "")
			globalDir := t.TempDir()
			projectDir := t.TempDir()
			if tc.globalYAML != "" {
				writeYAML(t, globalDir, "config.yaml", tc.globalYAML)
			}
			if tc.projectYAML != "" {
				writeYAML(t, projectDir, "config.yaml", tc.projectYAML)
			}
			cfg, err := config.LoadFrom(globalDir, projectDir)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Worktrees.IsEnabled(); got != tc.want {
				t.Errorf("Worktrees.IsEnabled(): got %v, want %v", got, tc.want)
			}
		})
	}
}
