package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/akopichin/afm/contracts/browser"
	"github.com/akopichin/afm/contracts/config"
)

// Seam for tests.
var browserPreflightFn = func(cfg config.Config, mode browser.BrowserMode) (config.BrowserStatus, error) {
	return cfg.BrowserPreflight(mode)
}

// The probe may first pull the image; a stalled daemon must not hang afm.
var imageProbeTimeout = 5 * time.Minute

// Seam for tests; argv starts with "run", without "docker".
var dockerProtocolProbe = func(ctx context.Context, argv []string) (string, int) {
	cmd := exec.CommandContext(ctx, "docker", argv...)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return string(out), code
}

// AFM Desktop sets it so a stage browser opens inside the app.
const chromeExecutableEnv = "AFM_CHROME_EXECUTABLE"

// The epoch is random, never a run id.
func startBrowser(ctx context.Context, cfg config.Config, mode browser.BrowserMode) (*browser.Descriptor, func(), error) {
	noop := func() {}
	if path := os.Getenv(chromeExecutableEnv); path != "" {
		cfg.Browser.ExecutablePath = path
	}
	st, err := browserPreflightFn(cfg, mode)
	if err != nil {
		return nil, noop, err
	}
	if !st.Available {
		return nil, noop, nil
	}

	enable := cfg.Browser.EffectiveEnable()

	// The image's transport must match the host.
	if mode == browser.BrowserModeDocker {
		if perr := checkImageProtocol(ctx, cfg); perr != nil {
			// A probe ended by a stop request says nothing about the image.
			if enable == config.EnableOn || ctx.Err() != nil {
				return nil, noop, perr
			}
			fmt.Fprintf(os.Stderr, "warning: browser disabled: %v\n", perr)
			return nil, noop, nil
		}
	}

	epoch, err := browser.NewEpoch()
	if err != nil {
		return nil, noop, err
	}
	mgr, err := browser.New(browser.Options{
		ChromePath: cfg.Browser.ChromePath(),
		Headless:   cfg.Browser.IsHeadless(),
		Epoch:      epoch,
	})
	if err != nil {
		return nil, noop, degradeOrError(enable, err)
	}
	endpoint, appURL, err := browserEndpointAndAppURL(cfg, mode, mgr)
	if err != nil {
		_ = mgr.Close()
		return nil, noop, degradeOrError(enable, err)
	}
	desc := &browser.Descriptor{
		Version:  browser.TransportProtocolVersion,
		Endpoint: endpoint,
		Token:    mgr.Token(),
		AppURL:   appURL,
		Epoch:    epoch,
		Docker:   mode == browser.BrowserModeDocker,
	}
	return desc, func() { _ = mgr.Close() }, nil
}

// With auto, a flow must not fail because Chrome could not start.
func degradeOrError(enable config.EnableState, err error) error {
	if enable == config.EnableOn {
		return err
	}
	fmt.Fprintf(os.Stderr, "warning: browser disabled: %v\n", err)
	return nil
}

func browserEndpointAndAppURL(cfg config.Config, mode browser.BrowserMode, mgr *browser.Manager) (string, string, error) {
	_, port, err := net.SplitHostPort(mgr.Addr())
	if err != nil {
		return "", "", fmt.Errorf("browser: manager addr: %w", err)
	}
	if mode == browser.BrowserModeDocker {
		hostPort, perr := pickFreeLoopbackPort()
		if perr != nil {
			return "", "", perr
		}
		return "host.docker.internal:" + port, fmt.Sprintf("http://127.0.0.1:%d", hostPort), nil
	}
	return "127.0.0.1:" + port, fmt.Sprintf("http://127.0.0.1:%d", cfg.Browser.GetAppPort()), nil
}

func checkImageProtocol(ctx context.Context, cfg config.Config) error {
	v, err := probeImageBrowserProtocol(ctx, cfg.Docker.GetImage())
	if err != nil {
		return err
	}
	if v != browser.TransportProtocolVersion {
		return fmt.Errorf("browser transport protocol mismatch: host %d, image %d — rebuild/pull the matching afm image", browser.TransportProtocolVersion, v)
	}
	return nil
}

// No leading "afm": the image ENTRYPOINT already execs it.
func probeImageBrowserProtocol(ctx context.Context, image string) (int, error) {
	// Output is captured, so nothing else shows that the image is being pulled.
	fmt.Fprintf(os.Stderr, "afm: checking the browser transport of image %s (a new image is pulled first)...\n", image)
	ctx, cancel := context.WithTimeout(ctx, imageProbeTimeout)
	defer cancel()
	out, code := dockerProtocolProbe(ctx, []string{"run", "--rm", image, "browser", "protocol-version"})
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return 0, fmt.Errorf("image %q: browser protocol probe did not finish in %s; check that the Docker daemon is responsive", image, imageProbeTimeout)
	}
	if code != 0 {
		return 0, fmt.Errorf("image %q: browser protocol probe failed (exit %d): %s", image, code, strings.TrimSpace(out))
	}
	v, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("image %q: unparseable browser protocol version %q", image, strings.TrimSpace(out))
	}
	return v, nil
}

// The TOCTOU window to the real bind is tiny; a late bind failure is a clear startup error.
func pickFreeLoopbackPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// From the AFM_BROWSER_* env the host forwarded into the container.
func descriptorFromEnv() *browser.Descriptor {
	endpoint := os.Getenv("AFM_BROWSER_ENDPOINT")
	token := os.Getenv("AFM_BROWSER_TRANSPORT_TOKEN")
	epoch := os.Getenv("AFM_BROWSER_EPOCH")
	if endpoint == "" || token == "" || epoch == "" {
		return nil
	}
	return &browser.Descriptor{
		Version:  browser.TransportProtocolVersion,
		Endpoint: endpoint,
		Token:    token,
		AppURL:   os.Getenv("AFM_BROWSER_APP_URL"),
		Epoch:    epoch,
		Docker:   true, // the caller runs only inside afm's own container re-exec
	}
}

// 0 if absent or unparseable.
func portFromURL(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(u.Port())
	return p
}
