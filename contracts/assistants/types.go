// Package assistants: типы collaboration (профили, задачи, результаты, дерево задач, глубина делегирования).
// Не импортирует pkg/state и pkg/orchestrator, чтобы не было цикла.
package assistants

import (
	"encoding/json"
	"time"

	"github.com/akopichin/afm/contracts/budget"
)

// TaskID: уникален в пределах рана.
type TaskID string

// ProfileID: идентификатор профиля помощника.
type ProfileID string

// Profile: настроенный тип помощника.
type Profile struct {
	ID    ProfileID
	Title string
	// Имя настроенной команды/recipe. Пусто в профиле: наследуется; в снимке задачи пусто только у старых журналов.
	Command      string
	Instructions string
	Capabilities Capabilities
	// nil берёт collaboration.runtime_context; в снимке всегда nil, запись только в ExecutionBinding.
	RuntimeContext *RuntimeContext `json:",omitempty"`
	// Гарантия на момент создания задачи; пусто у Registry.Get, заполняет admission.
	ReadonlyEnforcement ReadonlyEnforcement
	// лимит расхода профиля по умолчанию; nil не задан
	Budget *budget.Spec `json:",omitempty"`
	// Frozen in the task snapshot, so profile edits affect only new tasks.
	StageContext *StageContext `json:",omitempty" yaml:"stage_context,omitempty"`
}

// Capabilities: что разрешено помощнику.
type Capabilities struct {
	Delegate bool
	Browser  bool // управляемый браузер; по умолчанию false
}

// Mode: блокирует ли незакрытая задача завершение стадии.
type Mode string

const (
	// не блокирует, результат это рекомендация
	ModeAdvisory Mode = "advisory"
	// нужен pass до завершения стадии
	ModeRequired Mode = "required"
)

// Valid also accepts empty, meaning Attach's default.
func (m Mode) Valid() bool {
	switch m {
	case "", ModeAdvisory, ModeRequired:
		return true
	default:
		return false
	}
}

// Trigger: когда помощника приглашают.
type Trigger string

const (
	// один ход
	TriggerOneShot Trigger = "one_shot"
	// на контрольных точках родителя
	TriggerCheckpoints Trigger = "checkpoints"
	// TriggerPreCompletion reviews the stage result before verification.
	TriggerPreCompletion Trigger = "pre_completion"
	// когда порождающая работа завершена
	TriggerOnCompletion Trigger = "on_completion"
	// Ждёт адресованных сообщений. Детям и continuation недоступен: отказ при admission, не в Valid.
	TriggerOnMessage Trigger = "on_message"
)

// Valid also accepts empty, meaning Attach's default.
func (t Trigger) Valid() bool {
	switch t {
	case "", TriggerOneShot, TriggerCheckpoints, TriggerPreCompletion, TriggerOnCompletion, TriggerOnMessage:
		return true
	default:
		return false
	}
}

// Scope: task of one stage, or a run-scoped standing role. Separate from agentcomm.Scope to avoid a dependency.
type Scope string

const (
	// Default; older task_created records have no scope, so empty must mean this.
	ScopeStage Scope = "stage"
	// run-scoped role without RootStageID
	ScopeRun Scope = "run"
)

// Valid also accepts empty, which means ScopeStage (older journals).
func (s Scope) Valid() bool {
	switch s {
	case "", ScopeStage, ScopeRun:
		return true
	default:
		return false
	}
}

// TaskStatus: жизненный цикл задачи, отдельный от stage-FSM.
type TaskStatus string

const (
	StatusWaitingParent   TaskStatus = "waiting_parent"
	StatusQueued          TaskStatus = "queued"
	StatusRunning         TaskStatus = "running"
	StatusWaitingChildren TaskStatus = "waiting_children"
	// Задача ждёт коллегу по mesh Wait и отдала слот конкурентности.
	StatusWaitingPeer TaskStatus = "waiting_peer"
	StatusWatching    TaskStatus = "watching"
	StatusPaused      TaskStatus = "paused"
	StatusCompleted   TaskStatus = "completed"
	StatusFailed      TaskStatus = "failed"
	StatusCancelled   TaskStatus = "cancelled"
)

// Terminal: задача больше не изменится.
func (s TaskStatus) Terminal() bool {
	switch s {
	case StatusCompleted, StatusFailed, StatusCancelled:
		return true
	default:
		return false
	}
}

// Verdict: вердикт помощника.
type Verdict string

const (
	VerdictPass         Verdict = "pass"
	VerdictNeedsChanges Verdict = "needs_changes"
	VerdictInconclusive Verdict = "inconclusive"
)

// ClosesGate: гейт закрывает только pass.
func (v Verdict) ClosesGate() bool {
	return v == VerdictPass
}

// Origin: кто создал задачу.
type Origin string

const (
	OriginUser      Origin = "user"
	OriginSideAgent Origin = "side_agent"
	OriginAssistant Origin = "assistant"
	// агент стадии через `afm agent spawn`
	OriginStageAgent Origin = "stage_agent"
)

// Task: задача помощника в дереве стадии.
type Task struct {
	ID    TaskID
	RunID string
	Scope Scope
	// empty for ScopeRun; else a non-script stage
	RootStageID      string
	ParentTaskID     *TaskID // nil для первого уровня (прямой потомок стадии)
	Depth            int     // вычисляет сервер через ComputeDepth; 1 для первого уровня
	PolicyRev        string  // DepthPolicy.Revision, под которой создана задача
	MaxDepthAtCreate int

	ProfileID ProfileID
	// копия на момент создания: правка профиля не меняет уже созданную задачу
	ProfileSnapshot Profile
	// зафиксировано при создании; nil у старых журналов: исполнитель из текущих flow/config
	Execution *ExecutionBinding

	Title       string
	Instruction string
	Mode        Mode
	Trigger     Trigger

	// Required skills and extra library (absolute path), frozen at creation; only a flow's team member has them.
	Skills    []string
	SkillsDir string

	Status       TaskStatus
	StatusReason string

	// счётчики против stale read
	RootGeneration   uint64
	ParentGeneration uint64
	TaskGeneration   uint64

	CreatedBy Origin
	CreatedAt time.Time
	StartedAt time.Time
	// нулевое, пока не терминальна
	FinishedAt time.Time
}

// ContextVersion: снимок контекста задачи, чтобы отклонить устаревший ответ.
type ContextVersion string

// Finding: одно наблюдение; Path и строки опциональны.
type Finding struct {
	ID        string  `json:"id"`
	Severity  string  `json:"severity"`
	Path      *string `json:"path,omitempty"`
	LineStart *int    `json:"line_start,omitempty"`
	LineEnd   *int    `json:"line_end,omitempty"`
	Detail    string  `json:"detail"`
}

// Result: содержимое kind:"result"; json-теги соответствуют схеме.
type Result struct {
	// Empty means no assessment, which never closes a required gate.
	Verdict         Verdict        `json:"verdict,omitempty"`
	Summary         string         `json:"summary"`
	Findings        []Finding      `json:"findings,omitempty"`
	Evidence        []string       `json:"evidence,omitempty"`
	ContextVersion  ContextVersion `json:"context_version,omitempty"`
	SuggestedChange string         `json:"suggested_change,omitempty"`
	Limitations     string         `json:"limitations,omitempty"`
	// Set by the server after mechanical repair; kept out of the schema so a model cannot claim it.
	Repaired bool `json:"repaired,omitempty"`
}

// DelegateRequest: один дочерний таск от kind:"delegate".
type DelegateRequest struct {
	ProfileID   ProfileID `json:"profile_id"`
	Title       string    `json:"title"`
	Instruction string    `json:"instruction"`
	Mode        Mode      `json:"mode"`
	Trigger     Trigger   `json:"trigger"`
}

// Continuation: как и когда вернуться к делегировавшему после завершения детей.
type Continuation struct {
	// когда будить родителя
	Trigger Trigger `json:"trigger"`
	// контекст для следующего хода родителя
	Note string `json:"note,omitempty"`
}

// rejects null settings before pointers turn them into absence
func (r *Profile) UnmarshalJSON(data []byte) error {
	if err := RejectNullStageContext(data, "StageContext"); err != nil {
		return err
	}
	if err := budget.RejectNullField(data, "Budget"); err != nil {
		return err
	}
	type plain Profile // no methods, so decoding does not recurse
	return json.Unmarshal(data, (*plain)(r))
}
