package accounting

// Bump on an incompatible change of the usage.jsonl line shape.
const usageRecordVersion = 1

// ScopeRunOverhead marks run-level usage (memory pipeline); "" means stage-attributed.
const ScopeRunOverhead = "run_overhead"

const costToleranceUSD = 0.01

// RateSnapshot keeps the rate used, so a record survives later pricing config changes.
type RateSnapshot struct {
	Key          string `json:"key"`
	Source       string `json:"source"` // "builtin" | "config"
	AsOf         string `json:"as_of,omitempty"`
	Input        Rate   `json:"input"`
	CacheRead    Rate   `json:"cache_read"`
	CacheWrite5m Rate   `json:"cache_write_5m"`
	CacheWrite1h Rate   `json:"cache_write_1h"`
	Output       Rate   `json:"output"`
	// The config card set input, output, cache_read and cache_write itself (money budgets).
	Explicit bool `json:"explicit,omitempty"`
}

// UsageRecord is one line of usage.jsonl: the usage of one process invocation.
type UsageRecord struct {
	RecordVersion int    `json:"record_version"`
	StartedAt     string `json:"started_at,omitempty"`
	FinishedAt    string `json:"finished_at,omitempty"`

	StageID string `json:"stage_id"`
	Phase   string `json:"phase"`
	Scope   string `json:"scope,omitempty"`

	// Task fields are omitempty so older lines still parse; "" means not a helper task.
	TaskID       string `json:"task_id,omitempty"`
	RootStageID  string `json:"root_stage_id,omitempty"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
	ExecutionID  string `json:"execution_id,omitempty"`
	ProfileID    string `json:"profile_id,omitempty"`

	Channel string `json:"channel,omitempty"`
	Schema  Schema `json:"schema,omitempty"`
	Model   string `json:"model,omitempty"`
	// Absent on older records.
	ModelSource string `json:"model_source,omitempty"`
	JobID       string `json:"job_id,omitempty"`

	Metered bool `json:"metered"`
	Priced  bool `json:"priced"`

	Tokens Tokens        `json:"tokens"`
	Rate   *RateSnapshot `json:"rate,omitempty"`

	EstimatedCostUSD float64  `json:"estimated_cost_usd"`
	ReportedCostUSD  *float64 `json:"reported_cost_usd,omitempty"`

	Reason   string   `json:"reason,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// BuildRecord prices one Observation and snapshots the rate used.
func BuildRecord(r *Resolver, obs Observation, stageID, phase, scope string) UsageRecord {
	rec := UsageRecord{
		RecordVersion:   usageRecordVersion,
		StageID:         stageID,
		Phase:           phase,
		Scope:           scope,
		Channel:         obs.Channel,
		Schema:          obs.Schema,
		Model:           obs.Model,
		ModelSource:     obs.ModelSource,
		JobID:           obs.JobID,
		Metered:         obs.Metered,
		Tokens:          obs.Tokens,
		ReportedCostUSD: obs.ReportedCostUSD,
		Reason:          obs.Reason,
		Warnings:        append([]string(nil), obs.Warnings...),
	}

	if !obs.Metered {
		return rec
	}

	rr, ok := r.Resolve(obs.Channel, obs.Model)
	if !ok {
		// Unknown rate is unpriced, not $0.
		return rec
	}
	if rr.missingCategory(obs.Tokens) {
		// A used category without a rate leaves the whole record unpriced, not partly $0.
		return rec
	}

	rec.Priced = true
	rec.EstimatedCostUSD = rr.cost(obs.Tokens)
	rec.Rate = &RateSnapshot{
		Key:          rr.key,
		Source:       rr.source,
		AsOf:         rr.asOf,
		Input:        rate(rr.card.Input),
		CacheRead:    rate(rr.card.CacheRead),
		CacheWrite5m: rr.cacheWriteRate(rr.card.CacheWrite5m),
		CacheWrite1h: rr.cacheWriteRate(rr.card.CacheWrite1h),
		Output:       rate(rr.card.Output),
		Explicit:     rr.explicit,
	}

	if obs.ReportedCostUSD != nil && costDiffers(*obs.ReportedCostUSD, rec.EstimatedCostUSD) {
		rec.Warnings = append(rec.Warnings, "reported_cost_differs_from_estimate")
	}

	return rec
}

// TaskMeta attributes a helper task invocation; execution_id tells repeats of one task apart.
type TaskMeta struct {
	TaskID       string
	RootStageID  string
	ParentTaskID string
	ProfileID    string
	ExecutionID  string
}

// BuildTaskRecord is BuildRecord plus task attribution.
func BuildTaskRecord(r *Resolver, obs Observation, meta TaskMeta, phase, scope string) UsageRecord {
	rec := BuildRecord(r, obs, meta.RootStageID, phase, scope)
	rec.TaskID = meta.TaskID
	rec.RootStageID = meta.RootStageID
	rec.ParentTaskID = meta.ParentTaskID
	rec.ProfileID = meta.ProfileID
	rec.ExecutionID = meta.ExecutionID
	return rec
}

// TaskCost is own and subtree cost of a task; Incomplete means $0 may be unknown, not free.
type TaskCost struct {
	TaskID         string
	OwnCostUSD     float64
	SubtreeCostUSD float64
	Incomplete     bool
}

// ComputeTaskCosts counts each record once; parentOf maps task id to parent task id ("" = top-level).
func ComputeTaskCosts(records []UsageRecord, parentOf map[string]string) map[string]*TaskCost {
	own := make(map[string]float64)
	ownIncomplete := make(map[string]bool)
	for _, rec := range records {
		if rec.TaskID == "" {
			continue
		}
		own[rec.TaskID] += rec.EstimatedCostUSD
		if !rec.Metered {
			ownIncomplete[rec.TaskID] = true
		}
	}

	children := make(map[string][]string)
	for id, parent := range parentOf {
		children[parent] = append(children[parent], id)
	}

	result := make(map[string]*TaskCost)
	var subtreeOf func(id string) (float64, bool)
	inProgress := make(map[string]bool)
	subtreeOf = func(id string) (float64, bool) {
		if r, ok := result[id]; ok {
			return r.SubtreeCostUSD, r.Incomplete
		}
		if inProgress[id] {
			return 0, false
		}
		inProgress[id] = true
		total := own[id]
		incomplete := ownIncomplete[id]
		for _, c := range children[id] {
			cTotal, cIncomplete := subtreeOf(c)
			total += cTotal
			incomplete = incomplete || cIncomplete
		}
		delete(inProgress, id)
		result[id] = &TaskCost{TaskID: id, OwnCostUSD: own[id], SubtreeCostUSD: total, Incomplete: incomplete}
		return total, incomplete
	}

	ids := make(map[string]bool, len(own)+len(parentOf))
	for id := range own {
		ids[id] = true
	}
	for id := range parentOf {
		ids[id] = true
	}
	for id := range ids {
		subtreeOf(id)
	}
	return result
}

func costDiffers(reported, estimated float64) bool {
	diff := reported - estimated
	if diff < 0 {
		diff = -diff
	}
	return diff > costToleranceUSD
}

// Summary aggregates a group of UsageRecords.
type Summary struct {
	Tokens  Tokens
	CostUSD float64
	// Priced only if there is a metered record and every metered one has a price.
	Priced    bool
	Models    []string
	Metered   int
	Unmetered int
	Unpriced  int
}

func summarize(recs []UsageRecord) Summary {
	var s Summary
	seenModel := make(map[string]bool)
	hasPriced := false
	allMeteredPriced := true

	for _, rec := range recs {
		s.Tokens = s.Tokens.Add(rec.Tokens)
		s.CostUSD += rec.EstimatedCostUSD

		if rec.Model != "" && !seenModel[rec.Model] {
			seenModel[rec.Model] = true
			s.Models = append(s.Models, rec.Model)
		}

		if !rec.Metered {
			s.Unmetered++
			continue
		}
		s.Metered++
		if rec.Priced {
			hasPriced = true
		} else {
			s.Unpriced++
			allMeteredPriced = false
		}
	}

	s.Priced = hasPriced && allMeteredPriced
	return s
}

// Ledger accumulates the UsageRecords of one run.
type Ledger struct {
	recs []UsageRecord
}

// Add appends one record.
func (l *Ledger) Add(rec UsageRecord) {
	l.recs = append(l.recs, rec)
}

// Records returns all records in insertion order.
func (l *Ledger) Records() []UsageRecord {
	return l.recs
}

// SummaryByStage skips run_overhead records and records without a stage.
func (l *Ledger) SummaryByStage() map[string]Summary {
	byStage := make(map[string][]UsageRecord)
	for _, rec := range l.Records() {
		if rec.Scope == ScopeRunOverhead || rec.StageID == "" {
			continue
		}
		byStage[rec.StageID] = append(byStage[rec.StageID], rec)
	}

	out := make(map[string]Summary, len(byStage))
	for stageID, recs := range byStage {
		out[stageID] = summarize(recs)
	}
	return out
}

// RunSummary includes run_overhead records.
func (l *Ledger) RunSummary() Summary {
	return summarize(l.Records())
}

// CoverageIssues groups unmetered and unpriced records.
func (l *Ledger) CoverageIssues() []CoverageIssue {
	return aggregateIssues(l.Records())
}
