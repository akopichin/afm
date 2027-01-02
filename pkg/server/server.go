package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/assistants"
	"github.com/akopichin/afm/contracts/config"
	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/server/workspace"
)

const (
	mimePNG  = "image/png"
	mimeJPEG = "image/jpeg"
	mimeGIF  = "image/gif"
	mimeWebP = "image/webp"
)

// The server has no writable store.
type RunStateReader interface {
	Snapshot() state.RunState
	History() ([]state.Transition, error)
}

// Subscribe only, no publishing.
type EventStream interface {
	Subscribe(bufSize int) (id uint64, events <-chan bus.Event)
	Unsubscribe(id uint64)
	SubscriberDroppedCount(id uint64) uint64
}

// Close must release every request and stream: Shutdown calls it before the run's state is closed.
type MCPHandler interface {
	http.Handler
	Close(ctx context.Context) error
}

type Server struct {
	runDir             string
	Description        string
	stages             RuntimeStageProvider
	store              RunStateReader
	uiBus              EventStream
	accounting         accounting.CostProvider // nil = accounting unsupported
	showMoney          bool                    // accounting.show_money
	truncateOutput     int                     // executor.truncate_output; 0 = без ограничения
	usageAnalytics     UsageAnalyticsSource    // nil = capability off
	usageMode          UsageAnalyticsMode      // никогда не пустой (New подставляет time_only)
	usageNow           func() time.Time        // подменяется в тестах
	actions            StageActions
	secondary          SecondaryActions
	flowActions        FlowActions                  // nil = 404
	reviewState        func() (string, []string)    // nil = "none"
	workspace          workspace.FS                 // nil = capability off
	sideAgent          SideAgentService             // nil = capability off
	assistantProfiles  AssistantProfilesService     // nil = capability off
	collaborationMode  assistants.CollaborationMode // никогда не пустой (New подставляет "team")
	hideAttachHelpers  bool                         // только видимость, не capability
	assistantActions   AssistantActions             // nil = capability off
	assistantsReader   AssistantsReader             // nil = capability off
	discussionService  DiscussionService            // nil = capability off
	graphActions       GraphActions                 // nil = capability off
	agentMesh          AgentMeshActions             // nil = capability off
	mesh               MeshActions                  // nil = capability off
	mcp                MCPHandler                   // nil = /mcp answers 404 mcp_disabled
	approval           ApprovalActions              // nil = capability off
	budgets            BudgetActions                // nil = capability off
	budgetExport       BudgetExportCheck            // nil = save_to_yaml недоступен
	ownerWaits         OwnerWaitActions             // nil, or no ownerTokenDigest = its routes 404
	ownerTokenDigest   *[sha256.Size]byte           // the token itself is not kept
	redact             func(string) string          // nil = environment secrets only
	commandNames       map[string]string
	unknownCommandName string // never empty (New defaults it)
	runtime            RuntimeInfo
	version            string
	ui                 http.Handler // nil = API-only
	httpSrv            *http.Server
	wsPongWait         time.Duration
	wsPingPeriod       time.Duration
	wsWriteWait        time.Duration
	// http.Server после Upgrade их не знает, поэтому Close рвёт их сам.
	webSockets webSocketSet

	// Закрывается в Shutdown, чтобы стрим-хендлеры не держали http.Server.Shutdown.
	done         chan struct{}
	shutdownOnce sync.Once
}

func (s *Server) ConnectedClients() int {
	return s.webSockets.count()
}

// Responses spanning several stages must call this once and reuse the result.
func (s *Server) stageConfigs() map[string]StageConfig {
	if s.stages == nil {
		return nil
	}
	return s.stages.StageConfigs()
}

func (s *Server) stageConfig(id string) StageConfig {
	return s.stageConfigs()[id]
}

// Runtime status and filesystem-derived flags belong to StageView.
type StageConfig struct {
	// From the runtime registry, so a stage added during the run has one too.
	Name        string
	Interactive bool
	AutoApprove bool
	IsScript    bool
	DependsOn   []string
	Buttons     []string // Labels only; the orchestrator resolves prompts.
	Artifacts   []DeclaredArtifact
	// In YAML order.
	Assistants []DeclaredAssistant
	// Default 1, explicit 0 allowed.
	PreCompletionMaxFailures int
	// Insertion points only: the plan file whose stages it adds.
	StagesFrom string
}

// Trigger and Mode are already defaulted.
type DeclaredAssistant struct {
	Profile   string             `json:"profile"`
	Name      string             `json:"name"`
	Trigger   assistants.Trigger `json:"trigger"`
	Mode      assistants.Mode    `json:"mode"`
	LoopEvery string             `json:"loop_every,omitempty"`
}

// In Path "./" means the stage's run directory.
type DeclaredArtifact struct {
	Name string
	Path string
}

// One call must return every stage from a single registry revision, so join several stages from one call.
type RuntimeStageProvider interface {
	StageConfigs() map[string]StageConfig
}

type StaticStageConfigs map[string]StageConfig

func (m StaticStageConfigs) StageConfigs() map[string]StageConfig { return map[string]StageConfig(m) }

type Config struct {
	Port        int
	RunDir      string
	Description string
	// nil means no stages.
	Stages     RuntimeStageProvider
	Store      RunStateReader
	Accounting accounting.CostProvider
	// Токены отображаются всегда.
	ShowMoney bool
	// executor.truncate_output: предел текста действий агента в истории, как в live-событиях. 0 = без ограничения.
	TruncateOutput int
	// nil = capability off. Не зависит от Accounting: без него доступно время.
	UsageAnalytics UsageAnalyticsSource
	// Пустое значение читается как time_only.
	UsageMode   UsageAnalyticsMode
	UIBus       EventStream
	Actions     StageActions
	Secondary   SecondaryActions
	FlowActions FlowActions
	ReviewState func() (string, []string)
	// nil = capability off. The caller closes it after the server stopped, once the run is closed.
	Workspace workspace.FS
	SideAgent SideAgentService // nil = capability off
	// nil = capability off.
	AssistantProfiles AssistantProfilesService
	// Пустое значение становится "team". Не зависит от AssistantProfiles.
	CollaborationMode assistants.CollaborationMode
	// Только видимость: attach через Feed, API и CLI остаётся.
	HideAttachHelpers bool
	// nil = capability off.
	AssistantActions AssistantActions
	AssistantsReader AssistantsReader
	// nil = capability off.
	DiscussionService DiscussionService
	// nil = capability off.
	GraphActions GraphActions
	// nil = capability off.
	AgentMesh AgentMeshActions
	// nil = capability off.
	Mesh MeshActions
	// nil = capability off.
	Budgets BudgetActions
	// nil keeps the route registered, answering 404 mcp_disabled.
	MCP MCPHandler
	// nil = capability off.
	Approval ApprovalActions
	// nil leaves the yaml block out.
	BudgetExport BudgetExportCheck
	// Both required: without the token the routes 404 rather than open to same-origin trust.
	OwnerWaits OwnerWaitActions
	OwnerToken string
	// Required, New panics without it: no fallback knows the run's secrets.
	RedactSecrets func(string) string
	// config command_names.
	CommandNames map[string]string
	// Empty means config.DefaultUnknownCommandName.
	UnknownCommandName string
	Version            string
	// nil = только API, "/" отвечает 404.
	UI      http.Handler
	Runtime RuntimeInfo
	// Нулевые значения берут дефолты из websocket.go.
	WSPongWait   time.Duration
	WSPingPeriod time.Duration
	WSWriteWait  time.Duration
}

// A server that could log a secret must not start.
func New(cfg Config) *Server {
	if cfg.RedactSecrets == nil {
		panic("server.New: Config.RedactSecrets is required (pass the run's secret redactor, for example Run.RedactSecrets)")
	}
	pongWait := cfg.WSPongWait
	if pongWait == 0 {
		pongWait = defaultWSPongWait
	}
	pingPeriod := cfg.WSPingPeriod
	if pingPeriod == 0 {
		pingPeriod = defaultWSPingPeriod
	}
	writeWait := cfg.WSWriteWait
	if writeWait == 0 {
		writeWait = defaultWSWriteWait
	}

	collaborationMode := cfg.CollaborationMode
	if collaborationMode == "" {
		collaborationMode = assistants.CollaborationModeTeam
	}
	unknownCommandName := cfg.UnknownCommandName
	if unknownCommandName == "" {
		unknownCommandName = config.DefaultUnknownCommandName
	}

	s := &Server{
		runDir:             cfg.RunDir,
		Description:        cfg.Description,
		stages:             cfg.Stages,
		store:              cfg.Store,
		uiBus:              cfg.UIBus,
		accounting:         cfg.Accounting,
		showMoney:          cfg.ShowMoney,
		truncateOutput:     cfg.TruncateOutput,
		usageAnalytics:     cfg.UsageAnalytics,
		usageMode:          usageModeOrClosed(cfg.UsageMode),
		usageNow:           time.Now,
		actions:            cfg.Actions,
		secondary:          cfg.Secondary,
		flowActions:        cfg.FlowActions,
		reviewState:        cfg.ReviewState,
		workspace:          cfg.Workspace,
		sideAgent:          cfg.SideAgent,
		assistantProfiles:  cfg.AssistantProfiles,
		collaborationMode:  collaborationMode,
		hideAttachHelpers:  cfg.HideAttachHelpers,
		assistantActions:   cfg.AssistantActions,
		assistantsReader:   cfg.AssistantsReader,
		discussionService:  cfg.DiscussionService,
		graphActions:       cfg.GraphActions,
		agentMesh:          cfg.AgentMesh,
		mesh:               cfg.Mesh,
		mcp:                cfg.MCP,
		approval:           cfg.Approval,
		budgets:            cfg.Budgets,
		budgetExport:       cfg.BudgetExport,
		ownerWaits:         cfg.OwnerWaits,
		redact:             cfg.RedactSecrets,
		commandNames:       cfg.CommandNames,
		unknownCommandName: unknownCommandName,
		version:            cfg.Version,
		runtime:            cfg.Runtime,
		wsPongWait:         pongWait,
		wsPingPeriod:       pingPeriod,
		wsWriteWait:        writeWait,
		ui:                 cfg.UI,
		done:               make(chan struct{}),
	}

	if cfg.OwnerToken != "" {
		digest := sha256.Sum256([]byte(cfg.OwnerToken))
		s.ownerTokenDigest = &digest
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/runtime", s.handleRuntime)
	mux.HandleFunc("/api/events", s.handleEvents)
	if s.usageAnalytics != nil {
		mux.HandleFunc("/api/usage/analytics", s.handleUsageAnalytics)
	}
	mux.HandleFunc("/api/stages/", s.routeStages)
	mux.HandleFunc("/api/files/", s.routeFiles)
	mux.HandleFunc("/api/flow/", s.routeFlow)
	mux.HandleFunc("POST /api/usage-limit/reset", s.handleLimitReset)
	// Без фичи запрос уходит в статику и получает 404. Нужны и точный путь, и поддерево.
	if s.sideAgent != nil {
		mux.HandleFunc("/api/side-agent", s.routeSideAgent)
		mux.HandleFunc("/api/side-agent/", s.routeSideAgent)
	}
	if s.assistantProfiles != nil {
		mux.HandleFunc("/api/assistant-profiles", s.handleAssistantProfiles)
	}
	// /api/stages/{id}/assistants lives in routeStages and checks capability per handler.
	if s.assistantActions != nil || s.assistantsReader != nil {
		mux.HandleFunc("/api/assistants/", s.routeAssistants)
	}
	if s.graphActions != nil {
		mux.HandleFunc("/api/run/graph/", s.routeRunGraph)
	}
	if s.agentMesh != nil {
		mux.HandleFunc("/api/agent-mesh/", s.routeAgentMesh)
	}
	if s.mesh != nil {
		mux.HandleFunc("/api/mesh/", s.routeMesh)
	}
	if s.budgets != nil {
		mux.HandleFunc("/api/budgets", s.routeBudgets)
		mux.HandleFunc("/api/budgets/", s.routeBudgets)
	}
	mux.HandleFunc("/ws", s.handleWebSocket)
	// Always registered: otherwise the UI's SPA fallback would answer /mcp with HTML.
	mux.HandleFunc("/mcp", s.routeMCP)
	if s.ui != nil {
		mux.Handle("/", s.ui)
	} else {
		mux.HandleFunc("/", http.NotFound)
	}

	s.httpSrv = &http.Server{
		Addr:              dashboardListenAddr(cfg.Port, config.ReExecedIntoContainer()),
		Handler:           browserGuard(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func dashboardListenAddr(port int, inContainer bool) string {
	if inContainer {
		return fmt.Sprintf(":%d", port)
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func (s *Server) routeStages(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case strings.HasSuffix(path, "/plan"):
		s.handlePlan(w, r)
	case strings.HasSuffix(path, "/approve") && r.Method == http.MethodPost:
		s.handleApprove(w, r)
	case strings.HasSuffix(path, "/approval") && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.routeApproval(w, r)
	case strings.HasSuffix(path, "/revise") && r.Method == http.MethodPost:
		s.handleRevise(w, r)
	case strings.HasSuffix(path, "/note") && r.Method == http.MethodPost:
		s.handleStageNote(w, r)
	case strings.HasSuffix(path, "/button") && r.Method == http.MethodPost:
		s.handleStageButton(w, r)
	case strings.HasSuffix(path, "/retry") && r.Method == http.MethodPost:
		s.handleRetry(w, r)
	case strings.HasSuffix(path, "/pause") && r.Method == http.MethodPost:
		s.handlePause(w, r)
	case strings.HasSuffix(path, "/continue") && r.Method == http.MethodPost:
		s.handleContinue(w, r)
	case strings.HasSuffix(path, "/retry-hook") && r.Method == http.MethodPost:
		s.handleRetryHook(w, r)
	case strings.HasSuffix(path, "/skip-hook") && r.Method == http.MethodPost:
		s.handleSkipHook(w, r)
	case isAttachmentUpload(r):
		s.handleUploadAttachment(w, r)
	case strings.Contains(path, "/artifacts/") && r.Method == http.MethodGet:
		s.handleArtifact(w, r)
	case strings.Contains(path, "/verify/") && strings.HasSuffix(path, "/report") && r.Method == http.MethodGet:
		s.handleVerifyReport(w, r)
	case strings.HasSuffix(path, "/dialog") && r.Method == http.MethodGet:
		s.handleDialogGet(w, r)
	case strings.HasSuffix(path, "/dialog/answer") && r.Method == http.MethodPost:
		s.handleDialogAnswer(w, r)
	case strings.HasSuffix(path, "/dialog/cancel") && r.Method == http.MethodPost:
		s.handleDialogCancel(w, r)
	case strings.HasSuffix(path, "/assistants") && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.routeStageAssistants(w, r, extractStageID(path, "/api/stages/", "/assistants"))
	case strings.HasSuffix(path, "/discussion") && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.routeStageDiscussion(w, r, extractStageID(path, "/api/stages/", "/discussion"))
	default:
		http.NotFound(w, r)
	}
}

// The one route whose body exceeds maxBodyBytes.
func isAttachmentUpload(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/stages/") && strings.HasSuffix(r.URL.Path, "/attachments")
}

func (s *Server) Handler() http.Handler {
	return s.httpSrv.Handler
}

// Returns the actual address.
func (s *Server) Start() (string, error) {
	ln, err := net.Listen("tcp", s.httpSrv.Addr)
	if err != nil {
		return "", fmt.Errorf("listen: %w", err)
	}
	return s.StartOn(ln)
}

// The port is known before the server starts.
func (s *Server) StartOn(ln net.Listener) (string, error) {
	go func() { _ = s.httpSrv.Serve(ln) }()
	return ln.Addr().String(), nil
}

func (s *Server) routeMCP(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeErrorCode(w, http.StatusNotFound, "mcp_disabled")
		return
	}
	LocalGuard(s.mcp).ServeHTTP(w, r)
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() { close(s.done) })
	// MCP streams and waits must end first, or http.Server.Shutdown would block on them.
	var mcpErr error
	if s.mcp != nil {
		mcpErr = s.mcp.Close(ctx)
	}
	return errors.Join(mcpErr, s.httpSrv.Shutdown(ctx))
}

// Unlike Shutdown, drops every connection without waiting; only WebSocket handlers are waited for.
func (s *Server) Close() error {
	s.shutdownOnce.Do(func() { close(s.done) })
	if s.mcp != nil {
		// An ended context starts the MCP stop without waiting for its handlers.
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		_ = s.mcp.Close(ended)
	}
	err := s.httpSrv.Close()
	s.webSockets.closeAll()
	return err
}
