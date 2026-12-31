// Package lifecyclehooks реализует observer-only хуки: команды получают JSON события в stdin и не меняют FSM.
package lifecyclehooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// EventType: публичное имя события, стабильный контракт: имена FSM и шины наружу не отдаются.
type EventType string

const (
	EventFlowStarted     EventType = "flow_started"
	EventFlowResumed     EventType = "flow_resumed"
	EventFlowRepeated    EventType = "flow_repeated" // со второго цикла repeat, вместо flow_started
	EventFlowFinished    EventType = "flow_finished"
	EventFlowFailed      EventType = "flow_failed"
	EventFlowInterrupted EventType = "flow_interrupted"
)

// События стадии.
const (
	EventStagePlanningStarted  EventType = "stage_planning_started"
	EventStagePlanReady        EventType = "stage_plan_ready"
	EventStageApproved         EventType = "stage_approved"
	EventStageRevisionStarted  EventType = "stage_revision_started"
	EventStageExecutionStarted EventType = "stage_execution_started"
	EventStageQuestionAsked    EventType = "stage_question_asked"
	EventStageQuestionAnswered EventType = "stage_question_answered"
	EventStageRetryScheduled   EventType = "stage_retry_scheduled"
	EventStageRetryStarted     EventType = "stage_retry_started"
	EventStagePaused           EventType = "stage_paused"
	EventStageResumed          EventType = "stage_resumed"
	EventStageFinished         EventType = "stage_finished"
	EventStageFailed           EventType = "stage_failed"
	// Стадия ждёт сброса usage-limit провайдера; reason содержит момент пробуждения с UTC.
	EventStageAwaitingQuota EventType = "stage_awaiting_quota"
	EventStageQuotaReset    EventType = "stage_quota_reset"
)

const (
	EventStageScriptStarted        EventType = "stage_script_started"
	EventStageScriptFinished       EventType = "stage_script_finished"
	EventStageScriptFailed         EventType = "stage_script_failed"
	EventStageScriptBeforeStarted  EventType = "stage_script_before_started"
	EventStageScriptBeforeFinished EventType = "stage_script_before_finished"
	EventStageScriptBeforeFailed   EventType = "stage_script_before_failed"
	EventStageScriptAfterStarted   EventType = "stage_script_after_started"
	EventStageScriptAfterFinished  EventType = "stage_script_after_finished"
	EventStageScriptAfterFailed    EventType = "stage_script_after_failed"
)

var flowEvents = map[EventType]bool{
	EventFlowStarted: true, EventFlowResumed: true, EventFlowRepeated: true, EventFlowFinished: true,
	EventFlowFailed: true, EventFlowInterrupted: true,
}

// IsFlowEvent: событие флоу, в stage-хуке недопустимо.
func IsFlowEvent(ev EventType) bool { return flowEvents[ev] }

// AllEvents возвращает весь публичный каталог событий.
func AllEvents() []EventType {
	return []EventType{
		EventFlowStarted, EventFlowResumed, EventFlowRepeated, EventFlowFinished, EventFlowFailed, EventFlowInterrupted,
		EventStagePlanningStarted, EventStagePlanReady, EventStageApproved,
		EventStageRevisionStarted, EventStageExecutionStarted,
		EventStageQuestionAsked, EventStageQuestionAnswered,
		EventStageRetryScheduled, EventStageRetryStarted,
		EventStagePaused, EventStageResumed, EventStageFinished, EventStageFailed,
		EventStageAwaitingQuota, EventStageQuotaReset,
		EventStageScriptStarted, EventStageScriptFinished, EventStageScriptFailed,
		EventStageScriptBeforeStarted, EventStageScriptBeforeFinished, EventStageScriptBeforeFailed,
		EventStageScriptAfterStarted, EventStageScriptAfterFinished, EventStageScriptAfterFailed,
	}
}

// EventSelector: `all` или список имён событий.
type EventSelector struct {
	All    bool
	Events []EventType
}

// UnmarshalYAML принимает `events: all` или список.
func (s *EventSelector) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Value != "all" {
			return fmt.Errorf("events: scalar must be \"all\", got %q", value.Value)
		}
		s.All = true
		return nil
	case yaml.SequenceNode:
		var evs []EventType
		if err := value.Decode(&evs); err != nil {
			return fmt.Errorf("events: %w", err)
		}
		s.Events = evs
		return nil
	default:
		return errors.New("events must be \"all\" or a list of event names")
	}
}

// SecretRef: "env:NAME" или "file:PATH".
type SecretRef string

// Hook: декларация хука, общая для слоёв config/flow/stage.
type Hook struct {
	ID         string        `yaml:"id"`
	Events     EventSelector `yaml:"events"`
	SkipEvents []EventType   `yaml:"skip_events,omitempty"`
	Command    string        `yaml:"command"`
	Timeout    time.Duration `yaml:"timeout,omitempty"` // 0 → DefaultHookTimeout
	Retries    int           `yaml:"retries,omitempty"` // 0 → одна попытка
	// Env: переменная хука → ссылка на секрет; источник проверяется при резолве.
	Env        map[string]SecretRef `yaml:"env,omitempty"`
	InheritEnv bool                 `yaml:"inherit_env,omitempty"`
	// ResolvedEnv: значения секретов только в памяти: не в payload и не в логи.
	ResolvedEnv map[string]string `yaml:"-"`
}

// RegisteredHook: StageID "" = все стадии, ID шаблона = все стадии из него.
type RegisteredHook struct {
	Hook    Hook
	StageID string
}

// Event: событие для Emit; Seq > 0 только у FSM-производных, из него строится event_id.
type Event struct {
	Type      EventType
	StageID   string
	StageName string
	// По Template стадия получает хуки шаблона; в payload не попадает.
	Template string
	From     string
	To       string
	Phase    string
	Reason   string
	Seq      uint64
	Time     time.Time
	// Key различает не-FSM события, повторяющиеся в одной активации стадии.
	Key string
	// Emit копирует Analytics, поздние изменения эмиттера в payload не попадают.
	Analytics *StageAnalytics
}

// AnalyticsVersion не зависит от schema_version конверта.
const AnalyticsVersion = 1

// Снимок копит все попытки стадии и её helper-потомков.
const AnalyticsScopeStageCumulative = "stage_cumulative"

// Nullable: значение или null (null ≠ 0); не указатель, чтобы копия снимка не делила память.
type Nullable[T any] struct {
	V     T
	Valid bool
}

// Known: известное значение, включая ноль.
func Known[T any](v T) Nullable[T] { return Nullable[T]{V: v, Valid: true} }

// MarshalJSON пишет null для неизвестного значения.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// StageAnalytics: блок data.analytics; денег нет, чтобы хук не раскрывал скрытые цены.
type StageAnalytics struct {
	Version       int                `json:"version"`
	AsOf          time.Time          `json:"as_of"`
	StageEventSeq uint64             `json:"stage_event_seq"`
	UsageRevision uint64             `json:"usage_revision"`
	JobsRevision  uint64             `json:"jobs_revision"`
	Scope         string             `json:"scope"`
	Timing        AnalyticsTiming    `json:"timing"`
	AgentJobs     AnalyticsAgentJobs `json:"agent_jobs"`
	Usage         AnalyticsUsage     `json:"usage"`
}

// AnalyticsTiming: WaitingMS = approval + helpers + backoff + scheduling.
type AnalyticsTiming struct {
	TotalMS      Nullable[int64] `json:"total_ms"`
	WorkMS       Nullable[int64] `json:"work_ms"`
	WaitingMS    Nullable[int64] `json:"waiting_ms"`
	PausedMS     Nullable[int64] `json:"paused_ms"`
	ApprovalMS   Nullable[int64] `json:"approval_ms"`
	HelpersMS    Nullable[int64] `json:"helpers_ms"`
	BackoffMS    Nullable[int64] `json:"backoff_ms"`
	SchedulingMS Nullable[int64] `json:"scheduling_ms"`
	Complete     bool            `json:"complete"`
	Reason       string          `json:"reason,omitempty"`
}

// DurationMS: сумма запусков, из-за параллельности не равна WorkMS.
type AnalyticsAgentJobs struct {
	Count       Nullable[int]   `json:"count"`
	Active      Nullable[int]   `json:"active"`
	Measured    Nullable[int]   `json:"measured"`
	UnknownTime Nullable[int]   `json:"unknown_time"`
	DurationMS  Nullable[int64] `json:"duration_ms"`
	Complete    bool            `json:"complete"`
	Reason      string          `json:"reason,omitempty"`
}

// AnalyticsUsage: токены завершённых к снимку запусков.
type AnalyticsUsage struct {
	Health        string                    `json:"health"`   // ok | unavailable
	Coverage      string                    `json:"coverage"` // full | partial | none, как accounting.Coverage
	MeteredJobs   Nullable[int]             `json:"metered_jobs"`
	UnmeteredJobs Nullable[int]             `json:"unmetered_jobs"`
	PendingJobs   Nullable[int]             `json:"pending_jobs"`
	Tokens        Nullable[AnalyticsTokens] `json:"tokens"`
	Reason        string                    `json:"reason,omitempty"`
}

// AnalyticsTokens: Total = все входные + Output.
type AnalyticsTokens struct {
	UncachedInput   uint64 `json:"uncached_input"`
	CacheRead       uint64 `json:"cache_read"`
	CacheWrite5m    uint64 `json:"cache_write_5m"`
	CacheWrite1h    uint64 `json:"cache_write_1h"`
	CacheWriteOther uint64 `json:"cache_write_other"`
	Output          uint64 `json:"output"`
	Total           uint64 `json:"total"`
}

// DispatcherConfig: метаданные рана для payload и env.
type DispatcherConfig struct {
	// ChildEnv transforms the already filtered environment for this run.
	ChildEnv func([]string) []string
	// BaseEnv is the hook's starting environment before filtering; nil takes this process's environment.
	BaseEnv []string
	// LookPath finds sh when hooks start with another PATH; nil takes exec.LookPath.
	LookPath func(file string) (string, error)
	FlowName string
	RunID    string
	RunDir   string
	RootDir  string
	Resumed  bool
	// Cycle: номер цикла repeat с 1; 0, вне repeat.
	Cycle int
	// MaxCycles: 0 = бесконечно; значим только при Cycle > 0.
	MaxCycles int
	// PreviousRunID пуст у цикла 1.
	PreviousRunID string
}

// FlowInfo — блок flow JSON-payload.
type FlowInfo struct {
	Name    string `json:"name"`
	RunID   string `json:"run_id"`
	Resumed bool   `json:"resumed"`
	RunDir  string `json:"run_dir"`
	RootDir string `json:"root_dir"`
	// MaxCycles: указатель: явный 0 сериализуется, отсутствие нет.
	Cycle         int    `json:"cycle,omitempty"`
	MaxCycles     *int   `json:"max_cycles,omitempty"`
	PreviousRunID string `json:"previous_run_id,omitempty"`
}

// StageInfo: блок stage JSON-payload, nil для flow-событий.
type StageInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Phase string `json:"phase,omitempty"`
}

// Payload — JSON-контракт hook-процесса (stdin).
type Payload struct {
	SchemaVersion int            `json:"schema_version"`
	EventID       string         `json:"event_id"`
	Event         EventType      `json:"event"`
	OccurredAt    time.Time      `json:"occurred_at"`
	Flow          FlowInfo       `json:"flow"`
	Stage         *StageInfo     `json:"stage,omitempty"`
	Reason        string         `json:"reason,omitempty"`
	Data          map[string]any `json:"data,omitempty"`
}

// BuildPayload собирает Payload из метаданных и события.
func BuildPayload(cfg DispatcherConfig, ev Event, eventID string) Payload {
	p := Payload{
		SchemaVersion: 1,
		EventID:       eventID,
		Event:         ev.Type,
		OccurredAt:    ev.Time,
		Flow: FlowInfo{
			Name: cfg.FlowName, RunID: cfg.RunID, Resumed: cfg.Resumed,
			RunDir: cfg.RunDir, RootDir: cfg.RootDir,
		},
		Reason: ev.Reason,
	}
	if cfg.Cycle > 0 {
		maxCycles := cfg.MaxCycles
		p.Flow.Cycle = cfg.Cycle
		p.Flow.MaxCycles = &maxCycles
		p.Flow.PreviousRunID = cfg.PreviousRunID
	}
	if ev.StageID != "" {
		p.Stage = &StageInfo{
			ID: ev.StageID, Name: ev.StageName,
			From: ev.From, To: ev.To, Phase: ev.Phase,
		}
	}
	if ev.Analytics != nil {
		p.Data = map[string]any{"analytics": *ev.Analytics}
	}
	return p
}
