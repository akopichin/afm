package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/docker"
	"github.com/akopichin/afm/contracts/flow"
)

// stubBrowserPreflight also moves TMPDIR into t.TempDir(): the browser manager creates and sweeps profile
// directories under os.TempDir(), which a test must not share with real runs.
func stubBrowserPreflight(t *testing.T, st config.BrowserStatus, err error) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	prev := browserPreflightFn
	t.Cleanup(func() { browserPreflightFn = prev })
	browserPreflightFn = func(config.Config, browser.BrowserMode) (config.BrowserStatus, error) {
		return st, err
	}
}

func withDockerExecSeam(t *testing.T, fn func(argv []string) (string, int)) {
	t.Helper()
	prev := dockerProtocolProbe
	t.Cleanup(func() { dockerProtocolProbe = prev })
	dockerProtocolProbe = func(_ context.Context, argv []string) (string, int) { return fn(argv) }
}

func endpointStillListening(endpoint string) bool {
	c, err := net.Dial("tcp", endpoint)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func argvAfterImage(argv []string, image string) []string {
	for i, a := range argv {
		if a == image {
			return argv[i+1:]
		}
	}
	return nil
}

func TestStartBrowser_NativeOwnsAndCleansUp(t *testing.T) {
	stubBrowserPreflight(t, config.BrowserStatus{Available: true}, nil)
	d, cleanup, err := startBrowser(context.Background(), config.Config{}, browser.BrowserModeNative)
	if err != nil || d == nil {
		t.Fatalf("want live manager, err=%v", err)
	}
	if !strings.HasPrefix(d.Endpoint, "127.0.0.1:") {
		t.Fatalf("native endpoint must be loopback, got %q", d.Endpoint)
	}
	if d.Epoch == "" {
		t.Fatal("startBrowser must generate a non-empty epoch")
	}
	if d.AppURL != "http://127.0.0.1:18080" { // native: app on host port directly, no publish
		t.Fatalf("native app URL wrong: %q", d.AppURL)
	}
	if !endpointStillListening(d.Endpoint) {
		t.Fatal("manager must be serving before cleanup")
	}
	cleanup()
	if endpointStillListening(d.Endpoint) {
		t.Fatal("cleanup must close the manager")
	}
}

func TestStartBrowser_OffWhenDisabled(t *testing.T) {
	fa := false
	d, cleanup, err := startBrowser(context.Background(), config.Config{Browser: config.BrowserConfig{Enabled: &fa}}, browser.BrowserModeNative)
	if err != nil || d != nil {
		t.Fatalf("disabled must be nil descriptor, got d=%v err=%v", d, err)
	}
	cleanup() // must be a safe no-op
}

func TestPickFreeLoopbackPort_IsBindable(t *testing.T) {
	p, err := pickFreeLoopbackPort()
	if err != nil {
		t.Fatalf("pick failed: %v", err)
	}
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if err != nil {
		t.Fatalf("picked port not bindable: %v", err)
	}
	_ = l.Close()
}

func TestDescriptorFromEnv_RebuildsTransport(t *testing.T) {
	t.Setenv("AFM_BROWSER_ENDPOINT", "host.docker.internal:5001")
	t.Setenv("AFM_BROWSER_TRANSPORT_TOKEN", "tok")
	t.Setenv("AFM_BROWSER_APP_URL", "http://127.0.0.1:54321")
	t.Setenv("AFM_BROWSER_EPOCH", "ep1")
	d := descriptorFromEnv()
	if d == nil || d.StageEndpoint("build") != "ws://host.docker.internal:5001/session/ep1/build" {
		t.Fatalf("in-container descriptor wrong: %+v", d)
	}
	if d.Token != "tok" || d.AppURL != "http://127.0.0.1:54321" {
		t.Fatalf("descriptor fields wrong: %+v", d)
	}
}

func TestProbeImageBrowserProtocol_Compatibility(t *testing.T) {
	var gotArgv []string
	withDockerExecSeam(t, func(argv []string) (string, int) {
		gotArgv = argv
		return fmt.Sprintf("%d\n", browser.TransportProtocolVersion), 0
	})
	v, err := probeImageBrowserProtocol(context.Background(), "img")
	if err != nil || v != browser.TransportProtocolVersion {
		t.Fatalf("matching image must be compatible: v=%d err=%v", v, err)
	}
	// Entrypoint prepends `afm`, so the probe must pass ONLY `browser
	// protocol-version` — never a leading `afm` (which would become `afm afm …`).
	if a := argvAfterImage(gotArgv, "img"); !reflect.DeepEqual(a, []string{"browser", "protocol-version"}) {
		t.Fatalf("probe must run exactly `browser protocol-version` (no leading afm), got %q", a)
	}
}

func TestProbeImageBrowserProtocol_IncompatibleSeverity(t *testing.T) {
	stubBrowserPreflight(t, config.BrowserStatus{Available: true}, nil)

	// Older image: different integer → EnableOn aborts with a clear error.
	withDockerExecSeam(t, func([]string) (string, int) { return "0\n", 0 })
	tr := true
	onCfg := config.Config{Browser: config.BrowserConfig{Enabled: &tr}, Docker: config.DockerConfig{Image: "img"}}
	if _, _, err := startBrowser(context.Background(), onCfg, browser.BrowserModeDocker); err == nil || !strings.Contains(err.Error(), "protocol") {
		t.Fatalf("version mismatch under EnableOn must be a clear hard error, got %v", err)
	}

	// Older image with no subcommand → non-zero exit; EnableAuto degrades.
	withDockerExecSeam(t, func([]string) (string, int) { return "unknown command \"protocol-version\"\n", 1 })
	autoCfg := config.Config{Docker: config.DockerConfig{Image: "img"}} // nil enabled → auto
	d, _, err := startBrowser(context.Background(), autoCfg, browser.BrowserModeDocker)
	if err != nil || d != nil {
		t.Fatalf("auto + incompatible image must degrade silently, got d=%v err=%v", d, err)
	}
}

func TestStartBrowser_DockerFreshAndResumedGetFreshEpoch(t *testing.T) {
	stubBrowserPreflight(t, config.BrowserStatus{Available: true}, nil)
	withDockerExecSeam(t, func([]string) (string, int) {
		return fmt.Sprintf("%d\n", browser.TransportProtocolVersion), 0
	})
	cfg := config.Config{Docker: config.DockerConfig{Image: "img"}}
	d1, cl1, err := startBrowser(context.Background(), cfg, browser.BrowserModeDocker)
	if err != nil || d1 == nil {
		t.Fatalf("docker start: %v", err)
	}
	defer cl1()
	d2, cl2, err := startBrowser(context.Background(), cfg, browser.BrowserModeDocker)
	if err != nil || d2 == nil {
		t.Fatalf("docker start 2: %v", err)
	}
	defer cl2()
	if d1.Epoch == "" || d2.Epoch == "" || d1.Epoch == d2.Epoch {
		t.Fatalf("each start must get a fresh epoch: %q vs %q", d1.Epoch, d2.Epoch)
	}
	if !strings.HasPrefix(d1.Endpoint, "host.docker.internal:") {
		t.Fatalf("docker endpoint must be host.docker.internal, got %q", d1.Endpoint)
	}
	if !strings.HasPrefix(d1.AppURL, "http://127.0.0.1:") {
		t.Fatalf("docker app URL must be a host loopback publish, got %q", d1.AppURL)
	}
}

func TestStartBrowser_ChromeExecutableEnvOverridesConfig(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var seen string
	prev := browserPreflightFn
	t.Cleanup(func() { browserPreflightFn = prev })
	browserPreflightFn = func(cfg config.Config, _ browser.BrowserMode) (config.BrowserStatus, error) {
		seen = cfg.Browser.ChromePath()
		return config.BrowserStatus{}, nil
	}
	cfg := config.Config{Browser: config.BrowserConfig{ExecutablePath: "/configured/chrome"}}
	if _, _, err := startBrowser(context.Background(), cfg, browser.BrowserModeNative); err != nil || seen != "/configured/chrome" {
		t.Fatalf("without the env the configured path must win: seen=%q err=%v", seen, err)
	}
	t.Setenv(chromeExecutableEnv, "/desktop/stage-chrome")
	if _, _, err := startBrowser(context.Background(), cfg, browser.BrowserModeNative); err != nil || seen != "/desktop/stage-chrome" {
		t.Fatalf("the env override must reach preflight and launch: seen=%q err=%v", seen, err)
	}
}

// A stalled Docker daemon ends in an error instead of hanging afm before the run exists.
func TestProbeImageBrowserProtocol_StalledDaemonTimesOut(t *testing.T) {
	prevTimeout, prevProbe := imageProbeTimeout, dockerProtocolProbe
	t.Cleanup(func() { imageProbeTimeout, dockerProtocolProbe = prevTimeout, prevProbe })
	imageProbeTimeout = 20 * time.Millisecond
	dockerProtocolProbe = func(ctx context.Context, _ []string) (string, int) {
		<-ctx.Done()
		return "", -1
	}

	_, err := probeImageBrowserProtocol(context.Background(), "img")

	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("err = %v, want a timeout error", err)
	}
}

// The probe captures docker's output, so it says on stderr what it waits for.
func TestProbeImageBrowserProtocol_AnnouncesItself(t *testing.T) {
	withDockerExecSeam(t, func([]string) (string, int) {
		return fmt.Sprintf("%d\n", browser.TransportProtocolVersion), 0
	})

	_, stderr := captureOutput(t, func() {
		if _, err := probeImageBrowserProtocol(context.Background(), "img"); err != nil {
			t.Error(err)
		}
	})

	if !strings.Contains(stderr, "image img") {
		t.Errorf("stderr = %q, want a line naming the image", stderr)
	}
}

// A run the browser preflight refuses must not have opened the dashboard tab first.
func TestReexecFlow_OpensNoTabWhenTheBrowserPreflightFails(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "test")
	stubBrowserPreflight(t, config.BrowserStatus{}, errors.New("browser: no chrome"))
	var opened []int
	prev := hostBrowserOpener
	hostBrowserOpener = func(port int) { opened = append(opened, port) }
	t.Cleanup(func() { hostBrowserOpener = prev })
	cfg := config.Config{Server: config.ServerConfig{Port: new(8901), OpenBrowser: new(true)}}
	f := &flow.Flow{Name: "f", Stages: []flow.Stage{{ID: "s", Agents: []flow.AgentType{flow.AgentAuto}}}}

	err := reexecFlow(context.Background(), t.TempDir(), f, runChoice{flow: f}, cfg, nil, "", launchDashboard, nil, func() bool { return false })

	if err == nil || !strings.Contains(err.Error(), "no chrome") {
		t.Fatalf("err = %v, want the browser preflight error", err)
	}
	if len(opened) != 0 {
		t.Errorf("a tab was opened for a run that was refused: %v", opened)
	}
}

// A run stopped before its container starts ends as a stop even when a preparation step refused it meanwhile, and
// opens no dashboard tab and starts no container.
func TestReexecFlow_StoppedRunEndsAsAStop(t *testing.T) {
	for _, tc := range []struct{ name, token string }{
		{name: "preparation succeeds", token: "test"},
		{name: "preparation refused", token: ""}, // claude in Docker needs an auth env var
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range config.ClaudeAuthEnvVars {
				t.Setenv(key, "")
			}
			t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", tc.token)
			stubBrowserPreflight(t, config.BrowserStatus{}, nil)
			var opened []int
			prev := hostBrowserOpener
			hostBrowserOpener = func(port int) { opened = append(opened, port) }
			t.Cleanup(func() { hostBrowserOpener = prev })
			dockerStarted := false
			docker.SetExecFunc(func(string, []string, []string) error {
				dockerStarted = true
				return nil
			})
			t.Cleanup(docker.ResetExecFunc)
			cfg := config.Config{Server: config.ServerConfig{Port: new(8901), OpenBrowser: new(true)}}
			f := &flow.Flow{Name: "f", Stages: []flow.Stage{{ID: "s", Agents: []flow.AgentType{flow.AgentAuto}}}}
			stopped, stop := context.WithCancel(context.Background())
			stop()

			err := reexecFlow(stopped, t.TempDir(), f, runChoice{flow: f}, cfg, nil, "", launchDashboard, nil, func() bool { return false })

			var exitErr *host.ExitError
			if !errors.As(err, &exitErr) || exitErr.Code != interruptedExitCode {
				t.Fatalf("err = %v, want exit code %d", err, interruptedExitCode)
			}
			if len(opened) != 0 || dockerStarted {
				t.Errorf("tabs opened = %v, docker started = %t; want neither after the stop", opened, dockerStarted)
			}
		})
	}
}
