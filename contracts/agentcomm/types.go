package agentcomm

import "time"

// ProtocolVersion versions mesh records so an older build refuses a newer journal.
const ProtocolVersion = 1

// ParticipantID is unique within a run: "user", "stage:<id>", "helper:<taskID>", "run:<profileID>", "side:<runID>".
// Opaque here: the orchestrator builds and parses it.
type ParticipantID string

// ParticipantKind is a participant's role; it never changes.
type ParticipantKind string

const (
	KindUser       ParticipantKind = "user"
	KindStageAgent ParticipantKind = "stage_agent"
	KindHelper     ParticipantKind = "helper"
	KindRunAgent   ParticipantKind = "run_agent"
	KindSideAgent  ParticipantKind = "side_agent"
)

// Valid reports whether k is a known kind; the zero value is not.
func (k ParticipantKind) Valid() bool {
	switch k {
	case KindUser, KindStageAgent, KindHelper, KindRunAgent, KindSideAgent:
		return true
	default:
		return false
	}
}

// Scope says whether a participant or thread lives with one stage or the whole run.
type Scope string

const (
	ScopeStage Scope = "stage"
	ScopeRun   Scope = "run"
)

// Valid reports whether s is a known scope; the zero value is not.
func (s Scope) Valid() bool {
	switch s {
	case ScopeStage, ScopeRun:
		return true
	default:
		return false
	}
}

// Participant is one addressable member of a run's mesh.
type Participant struct {
	ID    ParticipantID   `json:"id"`
	Kind  ParticipantKind `json:"kind"`
	Scope Scope           `json:"scope"`
	// Alias is the short mention name; may be empty.
	Alias string `json:"alias,omitempty"`
	// DisplayName is the UI label; the renderer falls back to Alias or ID.
	DisplayName string `json:"display_name,omitempty"`
	// Empty for run-scoped participants.
	StageID string `json:"stage_id,omitempty"`
	// False once terminal or without mesh capability; the participant stays in the roster.
	Reachable bool `json:"reachable"`
	// Empty when Reachable.
	UnreachableReason string `json:"unreachable_reason,omitempty"`
	// Derived on every roster read, never journaled; empty for stage agents, the user and the Side agent.
	Activity Activity `json:"activity,omitempty"`
	// Command the participant runs; derived on read, never journaled; empty for the user and a script stage.
	Command string `json:"command,omitempty"`
	// Read-only guarantee of a task-backed participant: "os" (OS sandbox) or "none" (container or prompt only).
	// Admitted is the value frozen at admission. Both derived on read; empty for stage agents, user and Side agent.
	ReadonlyEnforcement         string `json:"readonly_enforcement,omitempty"`
	AdmittedReadonlyEnforcement string `json:"admitted_readonly_enforcement,omitempty"`
}

// Activity is what a run agent or helper is doing now.
type Activity string

const (
	ActivityWorking Activity = "working"
	ActivityWaiting Activity = "waiting" // it is waiting for a colleague, its children or its parent
	ActivityIdle    Activity = "idle"    // a run agent between turns, with nothing to read
	ActivityPaused  Activity = "paused"
	ActivityDone    Activity = "done"
)

// Valid needs a non-empty ID and a known Kind and Scope.
func (p Participant) Valid() bool {
	return p.ID != "" && p.Kind.Valid() && p.Scope.Valid()
}

// ThreadID identifies a conversation within a run.
type ThreadID string

// ThreadStatus is a Thread's lifecycle state.
type ThreadStatus string

const (
	ThreadOpen   ThreadStatus = "open"
	ThreadClosed ThreadStatus = "closed"
)

// Valid reports whether s is a known ThreadStatus; the zero value is not.
func (s ThreadStatus) Valid() bool {
	switch s {
	case ThreadOpen, ThreadClosed:
		return true
	default:
		return false
	}
}

// ThreadBudgets caps a conversation.
type ThreadBudgets struct {
	// Zero means MaxThreadMessages, never unlimited.
	MaxMessages int `json:"max_messages,omitempty"`
}

// Thread has members fixed at open time; adding one means a new thread.
type Thread struct {
	ID      ThreadID        `json:"id"`
	Title   string          `json:"title,omitempty"`
	Scope   Scope           `json:"scope"`
	Members []ParticipantID `json:"members"`
	Status  ThreadStatus    `json:"status"`
	Budgets ThreadBudgets   `json:"budgets,omitempty"`
	// Stage whose feed the thread was opened from; empty outside a stage and in older journals.
	OriginStage string `json:"origin_stage,omitempty"`
}

// Valid needs an ID, at least one member and a known Status.
func (t Thread) Valid() bool {
	return t.ID != "" && len(t.Members) > 0 && t.Status.Valid()
}

// MessageID identifies a durable message within a run.
type MessageID string

// MessageKind affects delivery and linking only, never authority, consent or completion.
type MessageKind string

const (
	MessageKindMessage  MessageKind = "message"
	MessageKindRequest  MessageKind = "request"
	MessageKindReply    MessageKind = "reply"
	MessageKindResult   MessageKind = "result"
	MessageKindProposal MessageKind = "proposal"
)

// Valid reports whether k is a known MessageKind.
func (k MessageKind) Valid() bool {
	switch k {
	case MessageKindMessage, MessageKindRequest, MessageKindReply, MessageKindResult, MessageKindProposal:
		return true
	default:
		return false
	}
}

// Message is one durable entry in a thread.
type Message struct {
	ID         MessageID       `json:"id"`
	ThreadID   ThreadID        `json:"thread_id"`
	Sender     ParticipantID   `json:"sender_id"`
	Recipients []ParticipantID `json:"recipient_ids"`
	Kind       MessageKind     `json:"kind"`
	// Required for a reply; otherwise must name a message of the same thread.
	InReplyTo    *MessageID `json:"in_reply_to,omitempty"`
	Body         string     `json:"body"`
	ArtifactRefs []string   `json:"artifact_refs,omitempty"`
	// Passive turn result posted by afm: it waits in the inbox and never wakes the recipient.
	AutoResult bool `json:"auto_result,omitempty"`
	// Loop tick marker, set only by afm's scheduler and checked by the projection.
	LoopKey string `json:"loop_key,omitempty"`
	// assigned by the journal writer from the run's event-log sequence
	Seq uint64 `json:"seq"`
	// From the control record, never time.Now(), so replay is deterministic.
	CreatedAt time.Time `json:"created_at"`
}

// Valid checks shape only; ValidateMessage applies the full rules.
func (m Message) Valid() bool {
	return m.ID != "" && m.ThreadID != "" && m.Sender != "" && len(m.Recipients) > 0 && m.Kind.Valid()
}

// DeliveryStatus is one recipient's receipt; no status proves understanding, agreement or a completed fix.
type DeliveryStatus string

const (
	DeliveryAccepted      DeliveryStatus = "accepted"
	DeliveryDelivered     DeliveryStatus = "delivered"
	DeliveryAcknowledged  DeliveryStatus = "acknowledged"
	DeliveryAnswered      DeliveryStatus = "answered"
	DeliveryUndeliverable DeliveryStatus = "undeliverable"
)

// Valid reports whether s is a known DeliveryStatus.
func (s DeliveryStatus) Valid() bool {
	switch s {
	case DeliveryAccepted, DeliveryDelivered, DeliveryAcknowledged, DeliveryAnswered, DeliveryUndeliverable:
		return true
	default:
		return false
	}
}

// WaitID identifies a durable wait within a run.
type WaitID string

// WaitConditionKind is a closed set, so a condition the server cannot express is rejected at admission.
type WaitConditionKind string

const (
	// Satisfied by a recipient's reply to MessageID.
	WaitOnReplyTo WaitConditionKind = "reply_to"
	// Satisfied by a new message to the waiter in ThreadID.
	WaitOnAddressedMessage WaitConditionKind = "addressed_message"
	// Satisfied when the task is terminal, or for a run agent once a turn's result is recorded.
	WaitOnTaskResult WaitConditionKind = "task_result"
	// Satisfied when the board entry Key reaches Status.
	WaitOnBoardKey WaitConditionKind = "board_key"
	// Satisfied when stage StageID reaches Status.
	WaitOnStageStatus WaitConditionKind = "stage_status"
)

// Valid reports whether k is a known WaitConditionKind.
func (k WaitConditionKind) Valid() bool {
	switch k {
	case WaitOnReplyTo, WaitOnAddressedMessage, WaitOnTaskResult, WaitOnBoardKey, WaitOnStageStatus:
		return true
	default:
		return false
	}
}

// WaitCondition is a closed union; Kind selects the meaningful fields.
type WaitCondition struct {
	Kind WaitConditionKind `json:"kind"`

	// for WaitOnReplyTo
	MessageID MessageID `json:"message_id,omitempty"`
	// For WaitOnAddressedMessage; empty means any thread.
	ThreadID ThreadID `json:"thread_id,omitempty"`
	// For WaitOnTaskResult; a string to avoid importing assistants.
	TaskID string `json:"task_id,omitempty"`
	// for WaitOnBoardKey
	Key string `json:"key,omitempty"`
	// for WaitOnStageStatus
	StageID string `json:"stage_id,omitempty"`
	// Expected status, for WaitOnBoardKey and WaitOnStageStatus.
	Status string `json:"status,omitempty"`
}

// Valid needs a known Kind and its required fields.
func (c WaitCondition) Valid() bool {
	switch c.Kind {
	case WaitOnReplyTo:
		return c.MessageID != ""
	case WaitOnAddressedMessage:
		return true
	case WaitOnTaskResult:
		return c.TaskID != ""
	case WaitOnBoardKey:
		return c.Key != "" && c.Status != ""
	case WaitOnStageStatus:
		return c.StageID != "" && c.Status != ""
	default:
		return false
	}
}

// WaitStatus is a Wait's lifecycle.
type WaitStatus string

const (
	WaitPending   WaitStatus = "pending"
	WaitReady     WaitStatus = "ready"
	WaitCancelled WaitStatus = "cancelled"
	WaitExpired   WaitStatus = "expired"
	// WaitRunClosed: the run ended while the wait was pending; unlike WaitCancelled and WaitExpired.
	WaitRunClosed WaitStatus = "run_closed"
)

// Valid reports whether s is a known WaitStatus.
func (s WaitStatus) Valid() bool {
	switch s {
	case WaitPending, WaitReady, WaitCancelled, WaitExpired, WaitRunClosed:
		return true
	default:
		return false
	}
}

// Wait is a durable registration on a typed condition.
type Wait struct {
	ID        WaitID        `json:"id"`
	Waiter    ParticipantID `json:"waiter_id"`
	Condition WaitCondition `json:"condition"`
	// nil waits forever; the orchestrator requires one for a board_key with no known producer.
	Deadline *time.Time `json:"deadline,omitempty"`
	// context for the waiter on resume
	ContinuationNote string     `json:"continuation_note,omitempty"`
	Status           WaitStatus `json:"status"`
	// Why the wait left Pending unsatisfied (deadline, cancel, run closed); empty otherwise. Stored for replay.
	Reason string `json:"reason,omitempty"`
}

// Valid needs an ID, waiter, valid Condition and known Status.
func (w Wait) Valid() bool {
	return w.ID != "" && w.Waiter != "" && w.Condition.Valid() && w.Status.Valid()
}

// BoardEntry is one key's current value on the shared board.
type BoardEntry struct {
	AuthorID ParticipantID `json:"author_id"`
	Key      string        `json:"key"`
	// Increments per publish of a Key; the orchestrator does expected-version CAS on it.
	Version      int       `json:"version"`
	Status       string    `json:"status"`
	ArtifactRefs []string  `json:"artifact_refs,omitempty"`
	Seq          uint64    `json:"seq"`
	Ts           time.Time `json:"ts"`
}

// Valid needs AuthorID, Key and Version >= 1.
func (e BoardEntry) Valid() bool {
	return e.AuthorID != "" && e.Key != "" && e.Version >= 1
}
