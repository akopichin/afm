package config

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/akopichin/afm/contracts/browser"
)

// PinnedChromeDevtoolsMCPVersion re-exports the version pinned in pkg/browser.
const PinnedChromeDevtoolsMCPVersion = browser.PinnedChromeDevtoolsMCPVersion

const defaultBrowserAppPort = 18080

const defaultChromePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

// BrowserConfig configures host Chrome access through afm_chrome.
type BrowserConfig struct {
	// nil means auto
	Enabled *bool `yaml:"enabled,omitempty"`
	// default visible
	Headless *bool `yaml:"headless,omitempty"`
	// default 18080
	AppPort int `yaml:"app_port,omitempty"`
	// default: macOS Chrome
	ExecutablePath string `yaml:"executable_path,omitempty"`
}

// EnableState is the resolved tri-state of the capability.
type EnableState int

const (
	// offers tools when the host supports them, degrades silently
	EnableAuto EnableState = iota
	// preflight must succeed or the run fails
	EnableOn
	// capability disabled
	EnableOff
)

// BrowserStatus is a preflight outcome; Reason says why unavailable.
type BrowserStatus struct {
	Available bool
	Reason    string
}

type browserSeam struct {
	lookPath   func(string) (string, error)
	statFile   func(string) error
	mcpVersion func() (string, error)
}

var browserDefaultSeam = browserSeam{
	lookPath: exec.LookPath,
	// reject directories and non-executables before the first tool call
	statFile: func(p string) error {
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("%s is a directory, not the Chrome executable", p)
		}
		if fi.Mode()&0o111 == 0 {
			return fmt.Errorf("%s is not executable", p)
		}
		return nil
	},
	mcpVersion: func() (string, error) {
		out, err := exec.Command("chrome-devtools-mcp", "--version").Output()
		return string(out), err
	},
}

// EffectiveEnable: env AFM_BROWSER wins over yaml enabled.
func (b BrowserConfig) EffectiveEnable() EnableState {
	if v, set := envBool("AFM_BROWSER"); set {
		if v {
			return EnableOn
		}
		return EnableOff
	}
	if b.Enabled == nil {
		return EnableAuto
	}
	if *b.Enabled {
		return EnableOn
	}
	return EnableOff
}

// IsEnabled is true for auto or on; preflight decides whether to fail.
func (b BrowserConfig) IsEnabled() bool {
	return b.EffectiveEnable() != EnableOff
}

// GetAppPort returns the configured or default port.
func (b BrowserConfig) GetAppPort() int {
	if b.AppPort == 0 {
		return defaultBrowserAppPort
	}
	return b.AppPort
}

// IsHeadless: default is a visible window.
func (b BrowserConfig) IsHeadless() bool {
	return b.Headless != nil && *b.Headless
}

// ChromePath returns the configured path or the macOS default.
func (b BrowserConfig) ChromePath() string {
	if b.ExecutablePath != "" {
		return b.ExecutablePath
	}
	return defaultChromePath
}

// BrowserSupportedFor: claude-family agents and the codex adapter speak the MCP tool loop.
func (c Config) BrowserSupportedFor(command string) bool {
	resolved, _ := ResolveAgentCommand(command, c)
	if recipe, ok := c.Docker.Agents[resolved]; ok {
		switch recipe.Type {
		case "", ClaudeCommand, RecipeTypeCodex:
			return true
		default:
			return false
		}
	}
	return resolved == ClaudeCommand || resolved == codexAdapterCommand
}

// ValidateBrowser checks static fields only; no-op when off.
func (c Config) ValidateBrowser() error {
	if c.Browser.EffectiveEnable() == EnableOff {
		return nil
	}
	if p := c.Browser.AppPort; p != 0 && (p < 1024 || p > 65535) {
		return fmt.Errorf("browser.app_port: must be an unprivileged port 1024..65535, got %d", p)
	}
	return nil
}

// BrowserPreflight checks host prerequisites.
func (c Config) BrowserPreflight(mode browser.BrowserMode) (BrowserStatus, error) {
	return c.preflightWithSeam(mode, browserDefaultSeam)
}

func (c Config) preflightWithSeam(mode browser.BrowserMode, seam browserSeam) (BrowserStatus, error) {
	state := c.Browser.EffectiveEnable()
	if state == EnableOff {
		return BrowserStatus{Available: false, Reason: "browser disabled"}, nil
	}
	if reason := c.browserMissingPrereq(mode, seam); reason != "" {
		if state == EnableOn {
			return BrowserStatus{Available: false, Reason: reason}, fmt.Errorf("browser: %s", reason)
		}
		return BrowserStatus{Available: false, Reason: reason}, nil
	}
	return BrowserStatus{Available: true}, nil
}

// returns why a prerequisite is missing, or ""
func (c Config) browserMissingPrereq(mode browser.BrowserMode, seam browserSeam) string {
	chromePath := c.Browser.ChromePath()
	if err := seam.statFile(chromePath); err != nil {
		return fmt.Sprintf("Chrome not found at %q", chromePath)
	}
	// in Docker the image provides the MCP
	if mode == browser.BrowserModeNative {
		if path, err := seam.lookPath("chrome-devtools-mcp"); err != nil || path == "" {
			return fmt.Sprintf("chrome-devtools-mcp not installed (required pinned version %s; no install is attempted)", PinnedChromeDevtoolsMCPVersion)
		}
		ver, err := seam.mcpVersion()
		if err != nil || !mcpVersionMatches(ver, PinnedChromeDevtoolsMCPVersion) {
			return fmt.Sprintf("chrome-devtools-mcp version %q does not match required pinned %s", strings.TrimSpace(ver), PinnedChromeDevtoolsMCPVersion)
		}
	}
	// checked only here, when the manager would actually start
	if c.Server.GetPort() == c.Browser.GetAppPort() {
		return fmt.Sprintf("server.port (%d) conflicts with browser.app_port (%d)", c.Server.GetPort(), c.Browser.GetAppPort())
	}
	return ""
}

// whole token, so 1.10.1 never matches 1.10.10
func mcpVersionMatches(out, want string) bool {
	for _, f := range strings.Fields(out) {
		if strings.TrimPrefix(f, "v") == want {
			return true
		}
	}
	return strings.TrimSpace(out) == want
}
