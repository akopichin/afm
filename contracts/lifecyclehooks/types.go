// Package lifecyclehooks реализует observer-only lifecycle-хуки AFM: команды, получающие JSON-payload
// события в stdin. Ошибка хука никогда не меняет FSM.
package lifecyclehooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// EventType — публичное имя lifecycle-события. Стабильный контракт: сырые
// имена FSM (Ev*) и события шины наружу не отдаются.
type EventType string

// События флоу.
const (
	EventFlowStarted     EventType = "flow_started"
	EventFlowResumed     EventType = "flow_resumed"
	EventFlowRepeated    EventType = "flow_repeated" // начало цикла repeat со второго, вместо flow_started
	EventFlowFinished    EventType = "flow_finished"
	EventFlowFailed      EventType = "flow_failed"
	EventFlowInterrupted EventType = "flow_interrupted"
)

// События стадии (FSM-производные, кроме question_* на авто-ответах).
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
	// EventStageAwaitingQuota — агент упёрся в usage-limit провайдера, стадия ждёт сброса (durable park);
	// reason содержит момент пробуждения с явной UTC. EventStageQuotaReset — ожидание закончилось, стадия
	// возвращается к работе.
	EventStageAwaitingQuota EventType = "stage_awaiting_quota"
	EventStageQuotaReset    EventType = "stage_quota_reset"
)

// События script-стадии и script_before/script_after (не-FSM границы).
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

// IsFlowEvent сообщает, относится ли событие к флоу (недопустимо в stage hook).
func IsFlowEvent(ev EventType) bool { return flowEvents[ev] }

// AllEvents возвращает весь публичный каталог (для `events: all` и валидации).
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

// EventSelector: скаляр `all` или список имён событий (scalar-or-list, та же
// идиома, что flow.Input scalar-or-object).
type EventSelector struct {
	All    bool
	Events []EventType
}

// UnmarshalYAML декодирует `events: all` либо `events: [a, b]`.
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

// SecretRef — ссылка на источник секрета для env-переменной хука: либо "env:NAME", либо "file:PATH".
type SecretRef string

// Hook — декларация lifecycle-хука (одинаковая для config/flow/stage слоёв).
type Hook struct {
	ID         string        `yaml:"id"`
	Events     EventSelector `yaml:"events"`
	SkipEvents []EventType   `yaml:"skip_events,omitempty"`
	Command    string        `yaml:"command"`
	Timeout    time.Duration `yaml:"timeout,omitempty"` // 0 → DefaultHookTimeout в runner
	Retries    int           `yaml:"retries,omitempty"` // 0 → одна попытка
	// Env сопоставляет переменные хука ссылкам на секреты; наличие источника проверяется при резолве.
	Env map[string]SecretRef `yaml:"env,omitempty"`
	// InheritEnv — наследовать окружение afm-процесса целиком.
	InheritEnv bool `yaml:"inherit_env,omitempty"`
	// ResolvedEnv — резолвнутые значения Env (targetVar→value), проставляются при сборке dispatcher
	// (cmd/afm/run.go), только в памяти. Не сериализуется, не пишется в payload/логи.
	ResolvedEnv map[string]string `yaml:"-"`
}

// RegisteredHook — хук, вписанный в итоговый список: StageID "" = все стадии, ID шаблона = все стадии из него.
type RegisteredHook struct {
	Hook    Hook
	StageID string
}

// Event — событие, передаваемое в Emit. Seq > 0 только у FSM-производных
// (durable seq перехода) — из него строится стабильный event_id.
type Event struct {
	Type      EventType
	StageID   string
	StageName string
	// Template — flow.TemplateID шаблона, из которого создана стадия: по нему стадия получает хуки шаблона.
	// В payload не попадает.
	Template string
	From     string
	To       string
	Phase    string
	Reason   string
	Seq      uint64
	Time     time.Time
	// Key — необязательный дискриминатор для не-FSM stage-событий, которые внутри одной активации стадии
	// могут повториться с разной семантикой.
	Key string
	// Analytics — снимок стадии для stage_finished/stage_failed, собранный до Emit; Emit копирует его,
	// поэтому поздние изменения у эмиттера в payload не попадают.
	Analytics *StageAnalytics
}

// AnalyticsVersion — версия блока data.analytics, независимая от schema_version конверта.
const AnalyticsVersion = 1

// AnalyticsScopeStageCumulative — снимок копит все попытки стадии и её helper-потомков до этого события.
const AnalyticsScopeStageCumulative = "stage_cumulative"

// Nullable — значение или JSON null, когда итог неизвестен (null ≠ 0). Значимый тип вместо указателя:
// копия снимка не делит память с оригиналом.
type Nullable[T any] struct {
	V     T
	Valid bool
}

// Known — известное значение, включая настоящий ноль.
func Known[T any](v T) Nullable[T] { return Nullable[T]{V: v, Valid: true} }

// MarshalJSON пишет null для неизвестного значения.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// StageAnalytics — блок data.analytics: накопительные время и токены стадии на момент terminal-перехода.
// Денежных полей нет намеренно: хук не должен раскрывать скрытые цены.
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

// AnalyticsTiming — время стадии; WaitingMS = approval + helpers + backoff + scheduling.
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

// AnalyticsAgentJobs — AI-запуски стадии; DurationMS — их сумма, из-за параллельной работы она не равна WorkMS.
type AnalyticsAgentJobs struct {
	Count       Nullable[int]   `json:"count"`
	Active      Nullable[int]   `json:"active"`
	Measured    Nullable[int]   `json:"measured"`
	UnknownTime Nullable[int]   `json:"unknown_time"`
	DurationMS  Nullable[int64] `json:"duration_ms"`
	Complete    bool            `json:"complete"`
	Reason      string          `json:"reason,omitempty"`
}

// AnalyticsUsage — токены завершённых к моменту снимка запусков стадии.
type AnalyticsUsage struct {
	Health        string                    `json:"health"`   // ok | unavailable
	Coverage      string                    `json:"coverage"` // full | partial | none, как accounting.Coverage
	MeteredJobs   Nullable[int]             `json:"metered_jobs"`
	UnmeteredJobs Nullable[int]             `json:"unmetered_jobs"`
	PendingJobs   Nullable[int]             `json:"pending_jobs"`
	Tokens        Nullable[AnalyticsTokens] `json:"tokens"`
	Reason        string                    `json:"reason,omitempty"`
}

// AnalyticsTokens — разбивка токенов; Total = все входные + Output.
type AnalyticsTokens struct {
	UncachedInput   uint64 `json:"uncached_input"`
	CacheRead       uint64 `json:"cache_read"`
	CacheWrite5m    uint64 `json:"cache_write_5m"`
	CacheWrite1h    uint64 `json:"cache_write_1h"`
	CacheWriteOther uint64 `json:"cache_write_other"`
	Output          uint64 `json:"output"`
	Total           uint64 `json:"total"`
}

// DispatcherConfig — метаданные рана для payload/env.
type DispatcherConfig struct {
	// ChildEnv transforms the already filtered environment for this run.
	ChildEnv func([]string) []string
	// BaseEnv is the environment a hook starts from: all of it but transport variables with inherit_env, the
	// minimal list otherwise. Nil takes this process's environment.
	BaseEnv []string
	// LookPath finds the sh a hook runs in, for a caller whose hooks start with another PATH than this process's.
	// Nil takes exec.LookPath.
	LookPath func(file string) (string, error)
	FlowName string
	RunID    string
	RunDir   string
	RootDir  string
	Resumed  bool
	// Cycle — номер цикла repeat с 1; 0 — флоу вне repeat (cycle/max_cycles/previous_run_id не публикуются).
	Cycle int
	// MaxCycles — лимит циклов repeat (0 = бесконечно); значим только при Cycle > 0.
	MaxCycles int
	// PreviousRunID — ран предыдущего цикла; пуст у цикла 1.
	PreviousRunID string
}

// FlowInfo — блок flow JSON-payload.
type FlowInfo struct {
	Name    string `json:"name"`
	RunID   string `json:"run_id"`
	Resumed bool   `json:"resumed"`
	RunDir  string `json:"run_dir"`
	RootDir string `json:"root_dir"`
	// Поля repeat отсутствуют вне режима repeat. MaxCycles — указатель, чтобы явный 0 (бесконечно)
	// сериализовался, а отсутствие — нет.
	Cycle         int    `json:"cycle,omitempty"`
	MaxCycles     *int   `json:"max_cycles,omitempty"`
	PreviousRunID string `json:"previous_run_id,omitempty"`
}

// StageInfo — блок stage JSON-payload (nil для flow-событий).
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
