// Package mcpserver exposes one running AFM run to an MCP client over Streamable HTTP.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/clock"
	"github.com/akopichin/afm/pkg/server"
)

const codeSessionLimit = "mcp_session_limit"

const (
	sessionIdleTimeout = 30 * time.Minute
	maxSessions        = 16
)

// The SDK counts only POSTs as activity, so pings keep a quiet session inside the idle timeout.
const KeepAliveEvery = sessionIdleTimeout / 6

// Legacy Approve is left out: approval goes through Approval.ApproveExpected only.
type StageCommands interface {
	Revise(ctx context.Context, stageID, feedback string) error
	CheckRevise(stageID string) error
	Retry(ctx context.Context, stageID string) error
	Pause(ctx context.Context, stageID string) error
	Continue(ctx context.Context, stageID string) error
	Answer(stageID, phase, qID, answer string, fromOptions bool) error
}

// A Service is bound to one run for life; a repeat cycle gets a new one.
type Config struct {
	RunID  string
	RunDir string
	Reader server.RunStateReader
	Events server.EventStream
	Stages server.RuntimeStageProvider
	// nil: the matching tools fail with not_allowed.
	Commands      StageCommands
	Approval      server.ApprovalActions
	Budgets       server.BudgetActions
	Cost          accounting.CostProvider
	ShowMoney     bool
	RedactSecrets func(string) string
	Groups        Groups
	Version       string
	// Zero means 30 minutes and 16.
	SessionTimeout time.Duration
	MaxSessions    int
	Clock          clock.Clock
}

// Service is the MCP endpoint of one run; it implements server.MCPHandler.
type Service struct {
	cfg    Config
	specs  map[string]ToolSpec
	runID  string
	server *sdkmcp.Server
	http   *sdkmcp.StreamableHTTPHandler

	mu     sync.Mutex
	closed bool
	// A reservation holds a slot until its request returns; Close drains them so no session appears after it.
	creating     int
	creatingWG   sync.WaitGroup
	onNewSession func() // test seam: runs while a creation holds its reservation
	onDrained    func() // test seam: admitted creations drained, about to sweep
	done         chan struct{}
	// Lives until Close and bounds the notifier.
	ctx    context.Context
	cancel context.CancelFunc

	// Belong to the notifier and waits.
	notifying  bool
	ready      chan struct{} // closed once the notifier has its baseline
	waiting    int
	changed    chan struct{}
	lastCursor string
	lastCost   string

	// Close waits for handlers and goroutines so nothing reads the run's state afterwards.
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeDone chan struct{}
}

func New(cfg Config) (*Service, error) {
	if cfg.Reader == nil {
		return nil, errors.New("mcpserver: Reader is required")
	}
	runID := cfg.RunID
	if runID == "" && cfg.RunDir != "" {
		runID = filepath.Base(cfg.RunDir)
	}
	if runID == "" {
		return nil, errors.New("mcpserver: RunID or RunDir is required")
	}
	s := &Service{cfg: cfg, specs: catalogByName(), runID: runID, done: make(chan struct{}), closeDone: make(chan struct{}), changed: make(chan struct{}), ready: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancel(context.Background()) //nolint:gosec // Close calls cancel
	s.server = sdkmcp.NewServer(&sdkmcp.Implementation{Name: "afm", Version: cfg.Version}, &sdkmcp.ServerOptions{
		SubscribeHandler:   s.subscribeHandler,
		UnsubscribeHandler: s.unsubscribeHandler,
	})
	s.registerStatusTool()
	s.registerEventsTool()
	s.registerArtifactTool()
	s.registerWaitTool()
	s.registerControlTools()
	s.registerResources()
	s.http = sdkmcp.NewStreamableHTTPHandler(
		func(*http.Request) *sdkmcp.Server {
			if s.onNewSession != nil {
				s.onNewSession()
			}
			return s.server
		},
		&sdkmcp.StreamableHTTPOptions{SessionTimeout: s.sessionTimeout()},
	)
	return s, nil
}

func (s *Service) sessionTimeout() time.Duration {
	if s.cfg.SessionTimeout > 0 {
		return s.cfg.SessionTimeout
	}
	return sessionIdleTimeout
}

func (s *Service) maxSessions() int {
	if s.cfg.MaxSessions > 0 {
		return s.cfg.MaxSessions
	}
	return maxSessions
}

func (s *Service) clk() clock.Clock {
	if s.cfg.Clock == nil {
		return clock.Real()
	}
	return s.cfg.Clock
}

// Without a redactor the text is returned as is.
func (s *Service) redact(text string) string {
	if s.cfg.RedactSecrets == nil {
		return text
	}
	return s.cfg.RedactSecrets(text)
}

func (s *Service) redactAll(texts []string) []string {
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = s.redact(t)
	}
	return out
}

func validStage(id string) bool { return server.ValidStageID(id) }

func (s *Service) enter() (release func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errClosed
	}
	s.wg.Add(1)
	return s.wg.Done, nil
}

func (s *Service) checkRun(runID string) error {
	if runID != s.runID {
		return &ToolError{Code: codeRunChanged, Kind: codeConflict, Message: "run_id does not match the run served by this endpoint"}
	}
	return nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	release, err := s.enter()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, codeClosed)
		return
	}
	defer release()
	if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "" {
		code, releaseSlot := s.admitSession()
		if code != "" {
			if code == codeSessionLimit {
				w.Header().Set("Retry-After", "5")
			}
			writeError(w, http.StatusServiceUnavailable, code)
			return
		}
		defer releaseSlot()
	}
	r, stopInterrupt := s.interruptible(w, r)
	defer stopInterrupt()
	s.http.ServeHTTP(w, r)
}

// Close must end pending network I/O or a stalled client holds it forever; call stop before the handler returns.
func (s *Service) interruptible(w http.ResponseWriter, r *http.Request) (_ *http.Request, stop func()) {
	ctx, cancel := context.WithCancel(r.Context())
	interrupted := make(chan struct{})
	stopAfter := context.AfterFunc(s.ctx, func() {
		defer close(interrupted)
		cancel()
		// A past deadline fails blocked I/O at once; closing the body first could wait behind that read.
		past := time.Unix(1, 0)
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(past)
		_ = rc.SetWriteDeadline(past)
		_ = r.Body.Close()
	})
	return r.WithContext(ctx), func() {
		if !stopAfter() {
			<-interrupted
		}
		cancel()
	}
}

// Atomic with the closed and capacity checks; a non-empty code means refused.
func (s *Service) admitSession() (code string, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return codeClosed, nil
	}
	// A creation that already registered its session counts twice briefly, which only refuses early.
	if s.sessionCount()+s.creating >= s.maxSessions() {
		return codeSessionLimit, nil
	}
	s.creating++
	s.creatingWG.Add(1)
	return "", func() {
		s.mu.Lock()
		s.creating--
		s.mu.Unlock()
		s.creatingWG.Done()
	}
}

func (s *Service) sessionCount() int {
	n := 0
	for range s.server.Sessions() {
		n++
	}
	return n
}

// Close interrupts requests and waits for every handler; idempotent and bounded by ctx.
func (s *Service) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.done)
		s.cancel()
		go func() {
			defer close(s.closeDone)
			s.creatingWG.Wait()
			if s.onDrained != nil {
				s.onDrained()
			}
			for ss := range s.server.Sessions() {
				_ = ss.Close()
			}
			s.wg.Wait()
		}()
	})
	select {
	case <-s.closeDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
