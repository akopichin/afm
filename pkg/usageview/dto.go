package usageview

import "time"

const (
	StoreOK          = "ok"
	StoreUnavailable = "unavailable"
	StoreAbsent      = "absent"   // legacy run: no agent-jobs.jsonl
	StoreDisabled    = "disabled" // accounting is off, usage.jsonl is not read
)

type Health struct {
	Usage string `json:"usage"`
	Jobs  string `json:"jobs"`
	// Attempts that never started a process: not jobs, no time.
	StartFailedJobs int `json:"start_failed_jobs,omitempty"`
}

const (
	CoverageFull    = "full"
	CoveragePartial = "partial"
	CoverageUnknown = "unknown"
)

// Completeness has no Tokens in time_only and no Price outside full.
type Completeness struct {
	Time   Coverage  `json:"time"`
	Tokens *Coverage `json:"tokens,omitempty"`
	Price  *Coverage `json:"price,omitempty"`
}

// Reasons are machine-readable.
type Coverage struct {
	Status  string   `json:"status"`
	Known   int      `json:"known"`
	Unknown int      `json:"unknown"`
	Reasons []string `json:"reasons,omitempty"`
}

type Metrics struct {
	Jobs       int  `json:"jobs"`
	ActiveJobs int  `json:"active_jobs"`
	AgentTime  Time `json:"agent_time"`
	Spend
}

// Embedded, so Tokens and Money appear next to their siblings.
type Spend struct {
	Tokens *Tokens `json:"tokens,omitempty"`
	Money  *Money  `json:"money,omitempty"`
}

// DurationMS is null when no job has a measured duration; running jobs count up to as_of.
type Time struct {
	DurationMS   *int64 `json:"duration_ms"`
	MeasuredJobs int    `json:"measured_jobs"`
	UnknownJobs  int    `json:"unknown_jobs"`
}

// Counts is null when no job is metered. For legacy usage the counters count usage records, which have no job.
type Tokens struct {
	Counts        *TokenCounts `json:"counts"`
	MeteredJobs   int          `json:"metered_jobs"`
	UnmeteredJobs int          `json:"unmetered_jobs"`
	PendingJobs   int          `json:"pending_jobs"` // running, usage not reported yet
}

// Total = uncached input + cache read + cache writes + output; ReasoningOutput is a part of Output.
type TokenCounts struct {
	UncachedInput   uint64 `json:"uncached_input"`
	CacheRead       uint64 `json:"cache_read"`
	CacheWrite5m    uint64 `json:"cache_write_5m"`
	CacheWrite1h    uint64 `json:"cache_write_1h"`
	CacheWriteOther uint64 `json:"cache_write_other"`
	Output          uint64 `json:"output"`
	ReasoningOutput uint64 `json:"reasoning_output"`
	Total           uint64 `json:"total"`
}

// EstimatedCostUSD is null when no job is priced.
type Money struct {
	EstimatedCostUSD *float64 `json:"estimated_cost_usd"`
	PricedJobs       int      `json:"priced_jobs"`
	UnpricedJobs     int      `json:"unpriced_jobs"`
}

const (
	AgentStage       = "stage"
	AgentHelper      = "helper"
	AgentRunAgent    = "run_agent"
	AgentVerify      = "verify"
	AgentAssistant   = "assistant"
	AgentRunOverhead = "run_overhead"
	AgentUnknown     = "unknown"
)

type Agent struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	Title           string `json:"title"`
	OutsideRunTotal bool   `json:"outside_run_total,omitempty"`
}

// ColorOrdinal is the order in which the model first appeared in the run; the client maps it to a color.
type ModelRef struct {
	Key          string `json:"key"`
	Channel      string `json:"channel"`
	Model        string `json:"model"`
	ColorOrdinal *int   `json:"color_ordinal"`
}

type StageRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type Scopes struct {
	RunWide      bool `json:"run_wide"`
	Unattributed bool `json:"unattributed"`
}

type Catalog struct {
	Stages []StageRef `json:"stages"`
	Agents []Agent    `json:"agents"`
	Models []ModelRef `json:"models"`
	Scopes Scopes     `json:"scopes"`
}

const (
	SourceObserved = "observed" // reported by the agent stream
	SourceHint     = "hint"     // taken from the configuration
	SourceLegacy   = "legacy"   // recorded before the source was kept
	SourceMixed    = "mixed"    // rows only: jobs differ

	ModelSingle  = "single"
	ModelMixed   = "mixed"
	ModelUnknown = "unknown"
)

type Row struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Null in agent rows with mixed or unknown models and in the Unknown model bucket.
	Agent       *Agent    `json:"agent,omitempty"`
	Model       *ModelRef `json:"model"`
	ModelState  string    `json:"model_state,omitempty"` // agent rows only
	ModelSource string    `json:"model_source,omitempty"`
	// Model rows only: how many distinct agents ran this model within the query scope.
	Agents int `json:"agents,omitempty"`
	Metrics
}

const (
	JobRunning     = "running"
	JobOK          = "ok"
	JobError       = "error"
	JobInterrupted = "interrupted"
	JobIdleTimeout = "idle_timeout"
	JobUsageLimit  = "usage_limit"
	JobCancelled   = "cancelled"
	JobYielded     = "yielded"
)

// DurationMS is null when the end is unknown and counts up to as_of for a running job.
// RunOffsetMS is null when the job has no place on the run timeline.
type Job struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Agent       Agent     `json:"agent"`
	StageID     string    `json:"stage_id,omitempty"` // empty for run-wide jobs
	Model       *ModelRef `json:"model"`
	ModelSource string    `json:"model_source,omitempty"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"started_at"`
	RunOffsetMS *int64    `json:"run_offset_ms"`
	DurationMS  *int64    `json:"duration_ms"`
	Spend
}

// Total counts placed jobs before the Limit cut; Unplaced have no place on the run timeline.
type Timeline struct {
	RangeStartMS int64      `json:"range_start_ms"`
	RangeEndMS   int64      `json:"range_end_ms"`
	Intervals    []Interval `json:"intervals"`
	Total        int        `json:"total"`
	Limit        int        `json:"limit"`
	Truncated    bool       `json:"truncated,omitempty"`
	Unplaced     int        `json:"unplaced"`
}

type Interval struct {
	JobID       string `json:"job_id"`
	Title       string `json:"title"`
	AgentID     string `json:"agent_id"`
	ModelKey    string `json:"model_key,omitempty"`
	StageID     string `json:"stage_id,omitempty"`
	Status      string `json:"status"`
	RunOffsetMS int64  `json:"run_offset_ms"`
	DurationMS  int64  `json:"duration_ms"`
}

func (h Health) ForMode(mode Mode) Health {
	if !mode.HasTokens() {
		h.Usage = StoreDisabled
	}
	return h
}

func (c Completeness) ForMode(mode Mode) Completeness {
	if !mode.HasTokens() {
		c.Tokens = nil
	}
	if !mode.HasMoney() {
		c.Price = nil
	}
	return c
}

func (s Spend) ForMode(mode Mode) Spend {
	if !mode.HasTokens() {
		s.Tokens = nil
	}
	if !mode.HasMoney() {
		s.Money = nil
	}
	return s
}

func (m Metrics) ForMode(mode Mode) Metrics {
	m.Spend = m.Spend.ForMode(mode)
	return m
}

func (j Job) ForMode(mode Mode) Job {
	j.Spend = j.Spend.ForMode(mode)
	return j
}

func RowsForMode(rows []Row, mode Mode) []Row {
	out := make([]Row, len(rows))
	for i, row := range rows {
		row.Metrics = row.ForMode(mode)
		out[i] = row
	}
	return out
}

func JobsForMode(jobs []Job, mode Mode) []Job {
	out := make([]Job, len(jobs))
	for i, job := range jobs {
		out[i] = job.ForMode(mode)
	}
	return out
}
