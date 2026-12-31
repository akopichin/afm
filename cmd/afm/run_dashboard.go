package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/pkg/server"
	"github.com/akopichin/afm/pkg/web"
)

var (
	_ server.StageActions     = (*engine.StageControl)(nil)
	_ server.SecondaryActions = (*engine.StageControl)(nil)
	_ server.GraphActions     = engine.Graph(nil)
	_ server.FlowActions      = engine.FlowReview(nil)
)

func dashboardStageConfig(stages []flow.Stage, profileTitle func(string) string) map[string]server.StageConfig {
	configs := make(map[string]server.StageConfig, len(stages))
	for _, s := range stages {
		declared := make([]server.DeclaredArtifact, 0, len(s.Artifacts))
		for _, a := range s.Artifacts {
			declared = append(declared, server.DeclaredArtifact{Name: a.Name, Path: a.Path})
		}
		configs[s.ID] = server.StageConfig{
			Name:                     s.Name,
			Interactive:              s.Interactive,
			AutoApprove:              s.AutoApprove,
			IsScript:                 s.IsScript(),
			DependsOn:                s.DependsOn,
			Buttons:                  s.Buttons.Labels(),
			Artifacts:                declared,
			Assistants:               declaredAssistants(s.Assistants, profileTitle),
			PreCompletionMaxFailures: s.PreCompletion.CorrectionLimit(),
			StagesFrom:               s.StagesFrom,
		}
	}
	return configs
}

// Empty trigger and mode get Attach's defaults, which the engine keeps internal.
func declaredAssistants(in flow.StageAssistants, profileTitle func(string) string) []server.DeclaredAssistant {
	if len(in) == 0 {
		return nil
	}
	out := make([]server.DeclaredAssistant, 0, len(in))
	for _, a := range in {
		name := strings.TrimSpace(a.Title)
		if name == "" {
			name = profileTitle(a.Profile)
		}
		item := server.DeclaredAssistant{Profile: a.Profile, Name: name, Trigger: a.Trigger, Mode: a.Mode}
		if item.Trigger == "" {
			item.Trigger = assistants.TriggerOneShot
		}
		if item.Mode == "" {
			item.Mode = assistants.ModeAdvisory
		}
		if a.Loop != nil {
			item.LoopEvery = a.Loop.Every
		}
		out = append(out, item)
	}
	return out
}

// nil without a collaboration setup.
func profileRegistry(c *engine.Collaboration) *assistants.Registry {
	if c == nil {
		return nil
	}
	return c.Registry
}

// Falls back to the ID.
func profileTitles(reg *assistants.Registry) func(string) string {
	return func(id string) string {
		if reg != nil {
			if p, ok := reg.Get(assistants.ProfileID(id)); ok && strings.TrimSpace(p.Title) != "" {
				return strings.TrimSpace(p.Title)
			}
		}
		return id
	}
}

// Re-read from the registry on every call, so stages added during the run show up.
type registryStageProvider struct {
	reader   interface{ StageConfigs() []flow.Stage }
	profiles *assistants.Registry // nil: helper names fall back to the profile ID
}

func (p registryStageProvider) StageConfigs() map[string]server.StageConfig {
	return dashboardStageConfig(p.reader.StageConfigs(), profileTitles(p.profiles))
}

// OwnerToken must already be set: owner-wait routes exist only for a run with an owner.
func wireRunActions(sc *server.Config, cfg config.Config, mesh engine.Mesh, graph engine.Graph, review engine.FlowReview) {
	sc.FlowActions = review
	// Выключенный add_stage: GraphActions остаётся nil-интерфейсом (capability=false, маршруты графа 404).
	if cfg.AddStage.IsEnabled() {
		sc.GraphActions = graph
	}
	sc.AgentMesh = host.AgentActions(mesh)
	sc.Mesh = meshServerActions(mesh)
	if sc.OwnerToken != "" {
		sc.OwnerWaits = ownerWaitActions{mesh}
	}
}

// Names the write end of a private pipe for the run owner's token on a headless launch; only the number is passed.
const ownerTokenFDEnv = "AFM_OWNER_TOKEN_FD" //nolint:gosec // an env var name, not a credential

// Taken during package init, before afm starts anything, so no child inherits it. nil: no usable pipe.
var ownerTokenPipe = takeOwnerTokenFD()

// Where an operator sees the token; tests redirect it.
var controllingTerminal = "/dev/tty"

// Removed from env even when invalid. Descriptors 0-2 are refused: the token would reach the run log.
func takeOwnerTokenFD() *os.File {
	raw, set := os.LookupEnv(ownerTokenFDEnv)
	if !set {
		return nil
	}
	_ = os.Unsetenv(ownerTokenFDEnv)
	fd, err := strconv.Atoi(raw)
	if err != nil || fd <= 2 {
		_, _ = fmt.Fprintf(os.Stderr, "warning: %s must be a descriptor number above 2; ignoring it\n", ownerTokenFDEnv)
		return nil
	}
	pipe, err := adoptOwnerTokenFD(fd)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "warning: %s: descriptor %d %v; ignoring it\n", ownerTokenFDEnv, fd, err)
		return nil
	}
	return pipe
}

// The descriptor cannot cross into a container.
func releaseOwnerTokenForDocker(out io.Writer) {
	if ownerTokenPipe == nil {
		return
	}
	_ = ownerTokenPipe.Close()
	ownerTokenPipe = nil
	_, _ = fmt.Fprintf(out, "afm: %s is not supported in Docker mode; owner wait routes need a native run\n", ownerTokenFDEnv)
}

// 256 bits, hex.
func newOwnerToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// One per process: a later cycle has no channel left to hand a new one over. nil API port: no token.
func processOwnerToken(cfg config.Config, notice io.Writer) string {
	pipe := ownerTokenPipe
	ownerTokenPipe = nil
	if cfg.Server.GetPort() <= 0 {
		if pipe != nil {
			_ = pipe.Close() // nobody will write it; do not hold the operator's pipe open
		}
		return ""
	}
	return provisionOwnerToken(pipe, notice)
}

// "" (routes stay closed) when no channel works; notice says how, never what.
func provisionOwnerToken(pipe *os.File, notice io.Writer) string {
	token, err := newOwnerToken()
	if err != nil {
		_, _ = fmt.Fprintln(notice, "  owner wait recovery unavailable: cannot generate a token")
		return ""
	}
	channel, err := deliverOwnerToken(pipe, token)
	if err != nil {
		_, _ = fmt.Fprintf(notice, "  owner wait recovery unavailable: %v\n", err)
		return ""
	}
	_, _ = fmt.Fprintf(notice, "  owner token delivered once through %s\n", channel)
	return token
}

// Errors never carry the token. In afm's container /dev/tty is stdout, copied into the host log: no tty channel.
func deliverOwnerToken(pipe *os.File, token string) (channel string, err error) {
	if pipe != nil {
		return "the descriptor in " + ownerTokenFDEnv, writeOnce(pipe, token+"\n")
	}
	if config.ReExecedIntoContainer() {
		return "", errors.New("owner wait routes need a native run (token cannot be delivered safely from the container)")
	}
	tty, err := os.OpenFile(controllingTerminal, os.O_WRONLY, 0)
	if err != nil {
		return "", fmt.Errorf("no controlling terminal and %s is not set", ownerTokenFDEnv)
	}
	return "the controlling terminal", writeOnce(tty, "  owner token (shown once; for the owner wait recovery API): "+token+"\n")
}

func writeOnce(f *os.File, text string) error {
	_, writeErr := f.WriteString(text)
	return errors.Join(writeErr, f.Close())
}

// Seam для тестов; вкладку открывает только первый цикл.
var openBrowser = openBrowserTab

// Seam для тестов; вкладку контейнерного dashboard открывает хост.
var hostBrowserOpener = launchHostBrowserOpener

// announce: вкладка и URL один раз за процесс. ln: сокет --listen-any-port; nil: порт из cfg.
func startServerOn(cfg config.Config, sc server.Config, launch launchMode, announce bool, ln *net.TCPListener) (*server.Server, string, error) {
	if cfg.Server.GetPort() <= 0 {
		return nil, "", nil
	}
	sc.Port = cfg.Server.GetPort()
	if launch == launchDashboard {
		sc.UI = web.NewHandler(web.HandlerConfig{Theme: cfg.EffectiveTheme(), SkinDir: cfg.SkinDir})
	}
	sc.Version = version
	sc.CommandNames = cfg.CommandNames
	sc.UnknownCommandName = cfg.EffectiveUnknownCommandName()
	sc.ShowMoney = cfg.Accounting.ShowMoneyEnabled()
	sc.HideAttachHelpers = cfg.Collaboration.ShouldHideAttachHelpers()
	// Analytics ignores the cost display gate: with accounting hidden it still serves time.
	sc.UsageMode = server.UsageModeFor(cfg.Accounting.IsEnabled(), cfg.Accounting.ShowMoneyEnabled())
	srv := server.New(sc)
	addr, err := serveOn(srv, ln)
	if err != nil {
		_ = srv.Shutdown(context.Background())
		if launch == launchCore {
			return nil, "", fmt.Errorf("start API server: %w", err)
		}
		return nil, "", fmt.Errorf("start dashboard: %w", err)
	}
	// Listener addresses such as [::]:port are not client-facing URLs.
	_, port, _ := net.SplitHostPort(addr)
	dashURL := fmt.Sprintf("http://localhost:%s", port) //nolint:revive // local server is http
	mcpLine := ""
	if sc.MCP != nil {
		mcpLine = fmt.Sprintf("  mcp: %s/mcp\n", dashURL)
	}
	if launch == launchCore {
		if announce {
			_, _ = fmt.Fprintf(os.Stdout, "\n  api: %s\n%s\n", dashURL, mcpLine)
		}
		return srv, dashURL, nil
	}
	printDashboardURL(os.Stdout, dashURL, announce && !cfg.Server.IsOpenBrowser(), dashboardColorEnabled())
	if announce {
		_, _ = fmt.Fprint(os.Stdout, mcpLine)
	}
	if announce && cfg.Server.IsOpenBrowser() {
		openBrowser(dashURL)
	}
	return srv, dashURL, nil
}

// Keeps logs, pipes and CI free of escape codes; honors NO_COLOR.
func dashboardColorEnabled() bool {
	return os.Getenv("NO_COLOR") == "" && term.IsTerminal(int(os.Stdout.Fd()))
}

// Set off by blank lines, or it gets lost among the run header and stage logs.
func printDashboardURL(w io.Writer, url string, hint, color bool) {
	arrow, label, link, note := "➜", "dashboard:", url, "open this URL in your browser to follow the run"
	if color {
		arrow = colorGreen + arrow + colorReset
		label = colorBold + label + colorReset
		link = colorBold + colorCyan + link + colorReset
		note = colorGray + note + colorReset
	}
	_, _ = fmt.Fprintf(w, "\n  %s  %s %s\n", arrow, label, link)
	if hint {
		_, _ = fmt.Fprintf(w, "     %s\n", note)
	}
	_, _ = fmt.Fprintln(w)
}

// "" для неподдерживаемой ОС.
func browserCmd() string {
	switch runtime.GOOS {
	case "darwin":
		return "open"
	case "linux":
		return "xdg-open"
	default:
		return ""
	}
}

func openBrowserTab(url string) {
	cmd := browserCmd()
	if cmd == "" || config.InContainer() {
		return
	}
	//nolint:gosec // opening a local URL in the browser is safe
	_ = exec.Command(cmd, url).Start()
}

func launchHostBrowserOpener(port int) {
	openCmd := browserCmd()
	if openCmd == "" {
		return
	}
	url := fmt.Sprintf("http://localhost:%d", port)
	script := fmt.Sprintf(`for i in $(seq 1 60); do curl -sf -m 1 %s >/dev/null 2>&1 && %s %s && break; sleep 1; done`, url, openCmd, url)
	c := exec.Command("sh", "-c", script)
	c.Stdin = nil
	c.Stdout = nil
	c.Stderr = nil
	//nolint:gosec // скрипт собран из констант и int-порта, не из пользовательского ввода
	_ = c.Start()
}

const extYAML = ".yaml"
const extYML = ".yml"

// Пауза после успеха, чтобы dashboard успел показать результат.
const dashboardExitGraceMinimum = 5 * time.Second

// Верхняя граница ожидания, пока подключён хотя бы один WS-клиент.
const dashboardExitGraceMaximum = 2 * time.Minute

const dashboardDrainPoll = 2 * time.Second

// Ctrl+C прерывает ожидание.
func waitForDashboardDrain(ctx context.Context, connectedClients func() int) {
	waitForDashboardDrainWithTiming(ctx, connectedClients, dashboardExitGraceMinimum, dashboardExitGraceMaximum, dashboardDrainPoll)
}

// Seam для тестов.
var drainDashboard = waitForDashboardDrain

// Ctrl+C прерывает ожидание.
func waitForDashboardGrace(ctx context.Context, grace time.Duration) {
	select {
	case <-time.After(grace):
	case <-ctx.Done():
	}
}

// Длительности параметризованы для тестов.
func waitForDashboardDrainWithTiming(ctx context.Context, connectedClients func() int, minGrace, maxGrace, pollInterval time.Duration) {
	select {
	case <-time.After(minGrace):
	case <-ctx.Done():
		return
	}

	deadline := time.Now().Add(maxGrace)
	for connectedClients() > 0 && time.Now().Before(deadline) {
		select {
		case <-time.After(pollInterval):
		case <-ctx.Done():
			return
		}
	}
}
