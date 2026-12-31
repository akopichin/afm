// Package agentjobs is the durable journal of AI subprocess boundaries (agent-jobs.jsonl).
// It never stores tokens, money, argv, environment or message text.
package agentjobs

import (
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

const (
	// FileName sits directly under a run (or side-agent) directory.
	FileName = "agent-jobs.jsonl"
	// RecordVersion is the only supported journal format.
	RecordVersion = 1

	// MaxTitleLen is in runes; keep message text out of Title.
	MaxTitleLen = 120
	// MaxReasonLen is in bytes.
	MaxReasonLen = 64
)

// RecordType is the "type" tag of a line.
type RecordType string

const (
	TypeHeader      RecordType = "header"
	TypeStarted     RecordType = "started"
	TypeFinished    RecordType = "finished"
	TypeStartFailed RecordType = "start_failed"
)

// Outcome says how a job ended.
type Outcome string

const (
	OutcomeOK          Outcome = "ok"
	OutcomeError       Outcome = "error"
	OutcomeInterrupted Outcome = "interrupted"
	OutcomeIdleTimeout Outcome = "idle_timeout"
	OutcomeUsageLimit  Outcome = "usage_limit"
	OutcomeCancelled   Outcome = "cancelled"
	OutcomeYielded     Outcome = "yielded"
)

var validOutcomes = map[Outcome]bool{
	OutcomeOK: true, OutcomeError: true, OutcomeInterrupted: true, OutcomeIdleTimeout: true,
	OutcomeUsageLimit: true, OutcomeCancelled: true, OutcomeYielded: true,
}

var (
	// ErrInvalidRecord: malformed record; the store is untouched.
	ErrInvalidRecord = errors.New("agentjobs: invalid record")
	// ErrConflictingRecord: a different fact is stored for that job.
	ErrConflictingRecord = errors.New("agentjobs: conflicting record")
	// ErrClosed: Append after Close.
	ErrClosed = errors.New("agentjobs: store closed")
)

// Header is the first line, written once: when recording began.
type Header struct {
	Type               RecordType `json:"type"`
	RecordVersion      int        `json:"record_version"`
	RecordingStartedAt time.Time  `json:"recording_started_at"`
	// active-timeline offset of the run at file creation
	BaseOffsetMS int64 `json:"base_offset_ms"`
}

// JobMeta is the job's identity; never put argv, env or user text in it.
type JobMeta struct {
	JobID        string `json:"job_id"`
	RunID        string `json:"run_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	AgentKind    string `json:"agent_kind,omitempty"`
	StageID      string `json:"stage_id,omitempty"`
	RootStageID  string `json:"root_stage_id,omitempty"`
	TaskID       string `json:"task_id,omitempty"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
	ProfileID    string `json:"profile_id,omitempty"`
	Phase        string `json:"phase,omitempty"`
	VerifyStep   int    `json:"verify_step,omitempty"`
	Turn         int    `json:"turn,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	// link a continuation to the CLI session and job it resumed
	SessionID string `json:"session_id,omitempty"`
	PrevJobID string `json:"prev_job_id,omitempty"`
	Title     string `json:"title,omitempty"`
	// Configured hint; the observed model is in usage.jsonl.
	Channel string `json:"channel,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Segment places a job on the active timeline; absent when there is none.
type Segment struct {
	RunStartedAt time.Time `json:"run_started_at"`
	// active time of earlier process segments
	BaseMS int64 `json:"elapsed_base_ms"`
	// job start on the active timeline
	OffsetMS int64 `json:"run_offset_ms"`
}

// IsZero lets encoding/json omit an absent segment.
func (s Segment) IsZero() bool { return s.RunStartedAt.IsZero() }

// Finished lines carry only JobID; readers join them to the started line.
type Record struct {
	Type RecordType `json:"type"`
	JobMeta
	// start, end or start-attempt instant
	At time.Time `json:"at"`

	Segment Segment `json:"segment,omitzero"` // started

	Outcome    Outcome `json:"outcome,omitempty"`     // finished
	DurationMS int64   `json:"duration_ms,omitempty"` // finished, measured on a monotonic clock

	// short machine code for start_failed, not error text
	Reason string `json:"reason,omitempty"`
}

// stored form: UTC, bounded text
func (r Record) normalized() Record {
	r.At = r.At.UTC()
	r.Segment.RunStartedAt = r.Segment.RunStartedAt.UTC()
	r.Title = clipRunes(r.Title, MaxTitleLen)
	r.Reason = clipBytes(r.Reason, MaxReasonLen)
	return r
}

func (r Record) validate() error {
	if r.JobID == "" {
		return fmt.Errorf("%w: empty job_id", ErrInvalidRecord)
	}
	if r.At.IsZero() {
		return fmt.Errorf("%w: zero time", ErrInvalidRecord)
	}
	switch r.Type {
	case TypeStarted:
	case TypeFinished:
		if !validOutcomes[r.Outcome] {
			return fmt.Errorf("%w: unknown outcome %q", ErrInvalidRecord, r.Outcome)
		}
		if r.DurationMS < 0 {
			return fmt.Errorf("%w: negative duration", ErrInvalidRecord)
		}
	case TypeStartFailed:
		if r.Reason == "" {
			return fmt.Errorf("%w: start_failed without reason", ErrInvalidRecord)
		}
	default:
		return fmt.Errorf("%w: unknown type %q", ErrInvalidRecord, r.Type)
	}
	return nil
}

func clipRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}

// cuts on a rune boundary
func clipBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
