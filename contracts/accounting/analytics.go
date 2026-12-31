package accounting

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/akopichin/afm/contracts/agentjobs"
)

// Dashboard and stage hook read model. Never reads files or run state: all views of one revision share Facts.

// Agent kinds mirror the participant ID prefixes the orchestrator assigns.
const (
	AgentKindStage       = "stage"
	AgentKindHelper      = "helper"
	AgentKindRunAgent    = "run_agent"
	AgentKindVerify      = "verify"
	AgentKindAssistant   = "assistant"
	AgentKindRunOverhead = "run_overhead"
	AgentKindUnknown     = "unknown"
)

// Keys of the buckets for work nobody could attribute.
const (
	UnattributedAgentID = "unattributed"
	RunOverheadAgentID  = "run_overhead"
	UnknownModelKey     = "unknown"
)

// Starts the Assistant's participant ID ("side:<run>"); alone it stands for an Assistant the metadata omits.
const assistantIDPrefix = "side"

const (
	// HealthAbsent: the run predates agent-jobs.jsonl.
	HealthAbsent Health = "absent"
	// HealthDisabled: accounting is off, so usage.jsonl is not read.
	HealthDisabled Health = "disabled"
)

// Model provenance beyond the collector's observed and hint.
const (
	ModelSourceLegacy = "legacy" // recorded before the source was kept
	ModelSourceMixed  = "mixed"  // rows only: the jobs differ
)

// How an agent row describes its models.
const (
	ModelStateSingle  = "single"
	ModelStateMixed   = "mixed"
	ModelStateUnknown = "unknown"
)

// Status of a job whose process is alive; finished jobs use their agentjobs outcome.
const JobRunning = "running"

// UsageState is the state of usage.jsonl as the caller saw it.
type UsageState string

const (
	UsageStateOK          UsageState = "ok"
	UsageStateUnavailable UsageState = "unavailable"
	UsageStateDisabled    UsageState = "disabled"
)

// StageMeta is a registry stage. StartedAt is zero if never started.
// StartUnknown: it ran before the run's timing was recorded, so earlier work is unknown whatever StartedAt says.
type StageMeta struct {
	ID           string
	Title        string
	StartedAt    time.Time
	StartUnknown bool
}

// AgentMeta names a participant, keyed by ID. TaskID lets usage that carries only the task find it.
type AgentMeta struct {
	ID     string
	Kind   string
	Title  string
	TaskID string
}

// AnalyticsMeta is what the orchestrator knows and the journals do not.
type AnalyticsMeta struct {
	// Part of the cache identity: it must change whenever anything below does.
	Revision uint64
	// When the journal's owner started: an older open job died. Zero means nothing is alive (offline read).
	// Does not end with the flow: the Assistant keeps working while the dashboard is up.
	LiveSince time.Time
	Stages    []StageMeta
	// The Assistant, if any, is the agent of kind assistant.
	Agents []AgentMeta
}

// AnalyticsInput is everything one Facts build reads.
type AnalyticsInput struct {
	Usage []UsageRecord
	// Outside the run total whether or not its job is on the journal.
	AssistantUsage []UsageRecord
	UsageRevision  uint64
	UsageState     UsageState
	Jobs           agentjobs.Snapshot
	Meta           AnalyticsMeta
}

// AgentRef is a participant as the views show it.
type AgentRef struct {
	ID              string
	Kind            string
	Title           string
	OutsideRunTotal bool
}

// ModelRef is a model by channel and ID. ColorOrdinal is first-appearance order; gaps are normal (hints count).
type ModelRef struct {
	Key          string
	Channel      string
	Model        string
	ColorOrdinal int
}

// AnalyticsHealth is the state of the two stores behind the facts.
type AnalyticsHealth struct {
	Usage Health
	Jobs  Health
	// Machine reasons (no_journal, corrupt_line, ...).
	JobsReasons []string
	// Attempts that never started a process; they are not jobs.
	StartFailed int
}

// Catalog lists what the filters can offer, ignoring the filters themselves.
type Catalog struct {
	Stages []StageMeta
	Agents []AgentRef
	Models []ModelRef
	Scopes CatalogScopes
}

// CatalogScopes tells which scope filters would find anything.
type CatalogScopes struct {
	RunWide      bool
	Unattributed bool
}

type entryKind int

const (
	entryJob entryKind = iota
	entryUsageOnly
	entryStartFailed
)

// A job joined with its usage; usage without a job and never-started attempts are kept, so no usage is lost.
type entry struct {
	kind        entryKind
	id          string
	title       string
	agentID     string
	stageID     string
	model       string // model key, empty when unknown
	modelSource string
	status      string
	at          time.Time // job start, else the usage record time
	endedAt     time.Time
	offsetMS    *int64
	durationMS  *int64 // measured by the executor; nil when unknown
	running     bool
	usage       entryUsage
	// Usage naming a job the journal does not have (yet): only its own fields attribute it.
	unjoined bool
	order    int
}

type entryUsage struct {
	present bool
	metered bool
	priced  bool
	tokens  Tokens
	costUSD float64
}

func (e *entry) outside(f *Facts) bool { return f.agents[e.agentID].OutsideRunTotal }

// Never started a process and left no usage: only counted.
func (e *entry) unseen() bool { return e.kind == entryStartFailed && !e.usage.present }

// Facts is the immutable aggregation of one revision of usage, jobs and metadata.
type Facts struct {
	usageRev, jobsRev, metaRev uint64
	usageState                 UsageState
	journal                    agentjobs.Snapshot // header and health only
	startFailed                int
	stages                     []StageMeta
	stageByID                  map[string]StageMeta
	entries                    []entry
	agents                     map[string]*AgentRef
	agentOrder                 []string
	models                     map[string]*ModelRef
	modelOrder                 []string
	scopes                     CatalogScopes
}

func (f *Facts) UsageRevision() uint64 { return f.usageRev }
func (f *Facts) JobsRevision() uint64  { return f.jobsRev }
func (f *Facts) MetaRevision() uint64  { return f.metaRev }

// Revision is the composite identity of the facts, as the API reports it.
func (f *Facts) Revision() string {
	return fmt.Sprintf("u%d.j%d.m%d", f.usageRev, f.jobsRev, f.metaRev)
}

func (f *Facts) Health() AnalyticsHealth {
	h := AnalyticsHealth{
		Usage:       Health(f.usageState),
		Jobs:        HealthOK,
		JobsReasons: slices.Clone(f.journal.Health.Reasons),
		StartFailed: f.startFailed,
	}
	switch {
	case f.legacyJournal():
		h.Jobs = HealthAbsent
	case f.journal.Health.Status == agentjobs.HealthUnavailable:
		h.Jobs = HealthUnavailable
	default:
		h.Jobs = HealthOK
	}
	return h
}

func (f *Facts) legacyJournal() bool {
	return slices.Contains(f.journal.Health.Reasons, agentjobs.ReasonNoJournal)
}

func (f *Facts) Catalog() Catalog {
	c := Catalog{Stages: slices.Clone(f.stages), Scopes: f.scopes}
	for _, id := range f.agentOrder {
		c.Agents = append(c.Agents, *f.agents[id])
	}
	for _, key := range f.modelOrder {
		c.Models = append(c.Models, *f.models[key])
	}
	return c
}

// RunCounts leaves out the Assistant and models only it used, matching the unfiltered breakdown rows.
type RunCounts struct {
	Models int
	Agents int
}

func (f *Facts) Counts() RunCounts {
	models, agents := map[string]bool{}, map[string]bool{}
	for i := range f.entries {
		e := &f.entries[i]
		if e.unseen() || e.outside(f) {
			continue
		}
		agents[e.agentID] = true
		if e.model != "" {
			models[e.model] = true
		}
	}
	return RunCounts{Models: len(models), Agents: len(agents)}
}

func absentJobs() agentjobs.Snapshot {
	return agentjobs.Snapshot{Health: agentjobs.Health{
		Status:  agentjobs.HealthUnavailable,
		Reasons: []string{agentjobs.ReasonNoJournal},
	}}
}

// BuildFacts joins the inputs once; the result shares nothing mutable with them.
func BuildFacts(in AnalyticsInput) *Facts {
	b := &builder{
		in:        in,
		facts:     &Facts{agents: map[string]*AgentRef{}, models: map[string]*ModelRef{}, stageByID: map[string]StageMeta{}},
		metaByID:  map[string]AgentMeta{},
		taskAgent: map[string]string{},
	}
	b.run()
	return b.facts
}

type builder struct {
	in       AnalyticsInput
	facts    *Facts
	metaByID map[string]AgentMeta
	// Not always helper:<task>.
	taskAgent map[string]string
	// Includes configured hints.
	seen []modelSighting
}

type modelSighting struct {
	key   string
	at    time.Time
	order int
}

func (b *builder) run() {
	f := b.facts
	f.usageRev, f.jobsRev, f.metaRev = b.in.UsageRevision, b.in.Jobs.Revision, b.in.Meta.Revision
	f.usageState = b.in.UsageState
	if f.usageState == "" {
		f.usageState = UsageStateOK
	}
	jobs := b.in.Jobs
	if jobs.Health.Status == "" {
		jobs = absentJobs()
	}
	f.journal = agentjobs.Snapshot{Header: jobs.Header, Revision: jobs.Revision, Health: agentjobs.Health{
		Status: jobs.Health.Status, Reasons: slices.Clone(jobs.Health.Reasons),
	}}

	f.stages = slices.Clone(b.in.Meta.Stages)
	for _, s := range f.stages {
		f.stageByID[s.ID] = s
	}
	for _, a := range b.in.Meta.Agents {
		b.metaByID[a.ID] = a
		if a.TaskID != "" {
			b.taskAgent[a.TaskID] = a.ID
		}
	}

	usageByJob := map[string][]UsageRecord{}
	for _, rec := range slices.Concat(b.in.Usage, b.in.AssistantUsage) {
		if rec.JobID != "" {
			usageByJob[rec.JobID] = append(usageByJob[rec.JobID], rec)
		}
	}
	claimed := b.collectJobs(jobs, usageByJob)
	b.collectUsageOnly(b.in.Usage, claimed, b.attributeUsage)
	b.collectUsageOnly(b.in.AssistantUsage, claimed, b.attributeAssistantUsage)
	b.settle()
}

// Returns the job IDs whose usage was consumed.
func (b *builder) collectJobs(jobs agentjobs.Snapshot, usageByJob map[string][]UsageRecord) map[string]bool {
	finished := map[string]agentjobs.Record{}
	for _, rec := range jobs.Records {
		if rec.Type == agentjobs.TypeFinished {
			finished[rec.JobID] = rec
		}
	}
	claimed := map[string]bool{}
	for _, rec := range jobs.Records {
		switch rec.Type {
		case agentjobs.TypeStarted:
			e := b.jobEntry(rec, finished[rec.JobID])
			if recs := usageByJob[rec.JobID]; len(recs) > 0 {
				e.usage = foldUsage(recs)
				b.adoptUsageModel(&e, recs)
				claimed[rec.JobID] = true
			}
			b.add(e)
		case agentjobs.TypeStartFailed:
			e := b.baseEntry(rec.JobMeta, entryStartFailed, rec.At)
			if recs := usageByJob[rec.JobID]; len(recs) > 0 {
				e.usage = foldUsage(recs)
				b.adoptUsageModel(&e, recs)
				claimed[rec.JobID] = true
			}
			b.facts.startFailed++
			b.add(e)
		default:
			// Finished lines are already joined to their started line.
		}
	}
	return claimed
}

func (b *builder) jobEntry(rec, end agentjobs.Record) entry {
	e := b.baseEntry(rec.JobMeta, entryJob, rec.At)
	if !rec.Segment.IsZero() {
		offset := rec.Segment.OffsetMS
		e.offsetMS = &offset
	}
	switch {
	case end.Type == agentjobs.TypeFinished:
		e.status = string(end.Outcome)
		e.endedAt = end.At
		d := end.DurationMS
		e.durationMS = &d
	case !b.in.Meta.LiveSince.IsZero() && !rec.At.Before(b.in.Meta.LiveSince):
		e.status, e.running = JobRunning, true
	default:
		// The process is gone, so the end is unknown and no timer may keep running.
		e.status = string(agentjobs.OutcomeInterrupted)
	}
	return e
}

// Usage may refine the model later.
func (b *builder) baseEntry(meta agentjobs.JobMeta, kind entryKind, at time.Time) entry {
	e := entry{kind: kind, id: meta.JobID, title: meta.Title, at: at, order: len(b.facts.entries)}
	e.agentID = b.agentForJob(meta)
	e.stageID = firstNonEmpty(meta.RootStageID, meta.StageID)
	if key := modelKey(meta.Channel, meta.Model); key != "" {
		e.model, e.modelSource = key, ModelSourceHint
		b.noteModel(key, meta.Channel, meta.Model, at, e.order)
	}
	return e
}

// A model the stream named beats the hint; it is seen at the job's end, so it takes no shown model's colour.
func (b *builder) adoptUsageModel(e *entry, recs []UsageRecord) {
	for _, rec := range recs {
		key := modelKey(rec.Channel, rec.Model)
		if key == "" {
			continue
		}
		e.model, e.modelSource = key, firstNonEmpty(rec.ModelSource, ModelSourceLegacy)
		seen := e.endedAt
		if seen.IsZero() {
			seen = latest(e.at, usageTime(rec))
		}
		b.noteModel(key, rec.Channel, rec.Model, seen, e.order)
		return
	}
}

func (b *builder) collectUsageOnly(usage []UsageRecord, claimed map[string]bool, attribute func(UsageRecord) (agentID, stageID string)) {
	for _, rec := range usage {
		if rec.JobID != "" && claimed[rec.JobID] {
			continue
		}
		e := entry{kind: entryUsageOnly, order: len(b.facts.entries), at: usageTime(rec), unjoined: rec.JobID != ""}
		e.usage = foldUsage([]UsageRecord{rec})
		e.agentID, e.stageID = attribute(rec)
		if key := modelKey(rec.Channel, rec.Model); key != "" {
			e.model, e.modelSource = key, firstNonEmpty(rec.ModelSource, ModelSourceLegacy)
			b.noteModel(key, rec.Channel, rec.Model, e.at, e.order)
		}
		b.add(e)
	}
}

func (b *builder) add(e entry) { b.facts.entries = append(b.facts.entries, e) }

func (b *builder) settle() {
	f := b.facts
	b.dropOverlappingOffsets()

	// Order of first appearance, not of discovery.
	order := make([]int, len(f.entries))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, c int) int { return f.entries[a].at.Compare(f.entries[c].at) })

	jobNo := map[string]int{}
	for _, i := range order {
		e := &f.entries[i]
		if e.kind == entryJob && e.title == "" {
			jobNo[e.agentID]++
			e.title = fmt.Sprintf("%s · job %d", f.agents[e.agentID].Title, jobNo[e.agentID])
		}
		if e.unseen() {
			continue
		}
		if !slices.Contains(f.agentOrder, e.agentID) {
			f.agentOrder = append(f.agentOrder, e.agentID)
		}
		if e.stageID == "" {
			if f.agents[e.agentID].Kind == AgentKindUnknown {
				f.scopes.Unattributed = true
			} else {
				f.scopes.RunWide = true
			}
		}
	}
	b.assignOrdinals()
	for i := range f.entries {
		e := &f.entries[i]
		if e.model != "" && !e.unseen() && !slices.Contains(f.modelOrder, e.model) {
			f.modelOrder = append(f.modelOrder, e.model)
		}
	}
	slices.SortFunc(f.modelOrder, func(a, c string) int { return f.models[a].ColorOrdinal - f.models[c].ColorOrdinal })
}

// A job ending after the next segment began lost its clock on resume: drop the offset, keep start and duration.
func (b *builder) dropOverlappingOffsets() {
	segmentBase := map[int64]bool{}
	for _, rec := range b.in.Jobs.Records {
		if rec.Type == agentjobs.TypeStarted && !rec.Segment.IsZero() {
			segmentBase[rec.Segment.BaseMS] = true
		}
	}
	bases := make([]int64, 0, len(segmentBase))
	for base := range segmentBase {
		bases = append(bases, base)
	}
	slices.Sort(bases)

	baseOf := map[string]int64{}
	for _, rec := range b.in.Jobs.Records {
		if rec.Type == agentjobs.TypeStarted && !rec.Segment.IsZero() {
			baseOf[rec.JobID] = rec.Segment.BaseMS
		}
	}
	for i := range b.facts.entries {
		e := &b.facts.entries[i]
		base, ok := baseOf[e.id]
		if e.kind != entryJob || !ok || e.offsetMS == nil || e.durationMS == nil {
			continue
		}
		next, found := slices.BinarySearch(bases, base)
		if found {
			next++
		}
		if next < len(bases) && *e.offsetMS+*e.durationMS > bases[next] {
			e.offsetMS = nil
		}
	}
}

func (b *builder) noteModel(key, channel, model string, at time.Time, order int) {
	if _, ok := b.facts.models[key]; !ok {
		b.facts.models[key] = &ModelRef{Key: key, Channel: channel, Model: model}
	}
	b.seen = append(b.seen, modelSighting{key: key, at: at, order: order})
}

// A configured hint counts as an appearance, so a later reported model renumbers nothing.
func (b *builder) assignOrdinals() {
	slices.SortStableFunc(b.seen, func(a, c modelSighting) int {
		if d := a.at.Compare(c.at); d != 0 {
			return d
		}
		return a.order - c.order
	})
	next := 0
	assigned := map[string]bool{}
	for _, s := range b.seen {
		if !assigned[s.key] {
			assigned[s.key] = true
			b.facts.models[s.key].ColorOrdinal = next
			next++
		}
	}
}

func (b *builder) agentForJob(meta agentjobs.JobMeta) string {
	if meta.AgentID == "" {
		return b.agentByFields(meta.StageID, meta.RootStageID, meta.TaskID)
	}
	kind := firstNonEmpty(meta.AgentKind, kindFromID(meta.AgentID))
	return b.register(meta.AgentID, kind)
}

func (b *builder) attributeUsage(rec UsageRecord) (agentID, stageID string) {
	if rec.Scope == ScopeRunOverhead {
		return b.register(RunOverheadAgentID, AgentKindRunOverhead), ""
	}
	stageID = firstNonEmpty(rec.RootStageID, rec.StageID)
	return b.agentByFields(rec.StageID, rec.RootStageID, rec.TaskID), stageID
}

// Whatever stage the record names: production says "side", which a flow stage may be called too.
func (b *builder) attributeAssistantUsage(UsageRecord) (agentID, stageID string) {
	return b.register(b.assistantID(), AgentKindAssistant), ""
}

func (b *builder) assistantID() string {
	for _, a := range b.in.Meta.Agents {
		if a.Kind == AgentKindAssistant {
			return a.ID
		}
	}
	return assistantIDPrefix
}

func (b *builder) agentByFields(stageID, rootStageID, taskID string) string {
	if id, ok := b.taskAgent[taskID]; ok {
		return b.register(id, kindFromID(id))
	}
	switch {
	case taskID != "":
		return b.register("helper:"+taskID, AgentKindHelper)
	case firstNonEmpty(rootStageID, stageID) != "":
		return b.register("stage:"+firstNonEmpty(rootStageID, stageID), AgentKindStage)
	default:
		return b.register(UnattributedAgentID, AgentKindUnknown)
	}
}

// The metadata adapter overrides kind and title when it knows the ID.
func (b *builder) register(id, kind string) string {
	if _, ok := b.facts.agents[id]; ok {
		return id
	}
	ref := AgentRef{ID: id, Kind: kind}
	if m, ok := b.metaByID[id]; ok {
		ref.Kind = firstNonEmpty(m.Kind, kind)
		ref.Title = m.Title
	}
	if ref.Title == "" {
		ref.Title = b.defaultTitle(ref)
	}
	ref.OutsideRunTotal = ref.Kind == AgentKindAssistant
	b.facts.agents[id] = &ref
	return id
}

func (b *builder) defaultTitle(ref AgentRef) string {
	rest := ref.ID
	if _, after, ok := strings.Cut(ref.ID, ":"); ok {
		rest = after
	}
	switch ref.Kind {
	case AgentKindStage:
		return b.stageTitle(rest)
	case AgentKindVerify:
		stage, _, _ := strings.Cut(rest, "#")
		return "Verify · " + b.stageTitle(stage)
	case AgentKindAssistant:
		return "Assistant"
	case AgentKindRunOverhead:
		return "Run overhead"
	case AgentKindUnknown:
		return "Unattributed"
	default:
		return rest
	}
}

func (b *builder) stageTitle(id string) string {
	if s, ok := b.facts.stageByID[id]; ok && s.Title != "" {
		return s.Title
	}
	return id
}

func kindFromID(id string) string {
	prefix, _, _ := strings.Cut(id, ":")
	switch {
	case id == RunOverheadAgentID:
		return AgentKindRunOverhead
	case prefix == "stage":
		return AgentKindStage
	case prefix == "helper":
		return AgentKindHelper
	case prefix == "run":
		return AgentKindRunAgent
	case prefix == "verify":
		return AgentKindVerify
	case prefix == assistantIDPrefix:
		return AgentKindAssistant
	default:
		return AgentKindUnknown
	}
}

// Metered and priced are counted as the run summary does.
func foldUsage(recs []UsageRecord) entryUsage {
	s := summarize(recs)
	return entryUsage{
		present: true,
		metered: s.Metered > 0,
		priced:  s.Priced,
		tokens:  s.Tokens,
		costUSD: s.CostUSD,
	}
}

// Channel/model keeps equal model names of different providers apart; no model ID, no key.
func modelKey(channel, model string) string {
	switch {
	case model == "":
		return ""
	case channel == "":
		return model
	default:
		return channel + "/" + model
	}
}

// A missing or broken stamp sorts first.
func usageTime(rec UsageRecord) time.Time {
	for _, s := range []string{rec.StartedAt, rec.FinishedAt} {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func latest(a, c time.Time) time.Time {
	if c.After(a) {
		return c
	}
	return a
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
