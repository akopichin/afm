package accounting

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/akopichin/afm/contracts/agentjobs"
)

// JobsSource is the live journal; *agentjobs.Store satisfies it.
type JobsSource interface {
	Snapshot() agentjobs.Snapshot
}

// AnalyticsSources are a run's live inputs. nil Usage: accounting off; nil Jobs: no journal; Meta may be nil.
type AnalyticsSources struct {
	Usage *Store
	// nil Usage is a failure (usage.jsonl could not be opened), not a choice.
	UsageOpenFailed bool
	Jobs            JobsSource
	Meta            func() AnalyticsMeta
	// The side agent's ledger and journal, joined as "outside the run total".
	Assistant *AssistantSources
}

// AssistantSources are the Assistant's inputs; either may be nil.
type AssistantSources struct {
	Usage *Store
	Jobs  JobsSource
}

// Analytics serves Facts for the live run, rebuilding only when usage, jobs or metadata changed.
type Analytics struct {
	src AnalyticsSources

	mu     sync.Mutex
	cached *Facts
	key    factsKey

	builds atomic.Int64 // test seam: rebuild count
	// Test seam, runs between copying the inputs and aggregating them.
	beforeAggregate func()
}

type factsKey struct {
	usageRev uint64
	usage    UsageState
	jobsRev  uint64
	metaRev  uint64
	// Revisions only grow, so equal values mean unchanged inputs.
	sideUsageRev uint64
	sideJobsRev  uint64
}

func NewAnalytics(src AnalyticsSources) *Analytics { return &Analytics{src: src} }

// Facts of the current revisions. Concurrent callers share one build; writers never wait, it works on copies.
func (a *Analytics) Facts() *Facts {
	jobs := absentJobs()
	if a.src.Jobs != nil {
		jobs = a.src.Jobs.Snapshot()
	}
	var sideJobs agentjobs.Snapshot
	if side := a.src.Assistant; side != nil && side.Jobs != nil {
		sideJobs = side.Jobs.Snapshot()
	}
	var meta AnalyticsMeta
	if a.src.Meta != nil {
		meta = a.src.Meta()
	}
	usageRev, usageState := a.usageIdentity()
	sideUsageRev, _ := a.assistantUsageIdentity()

	a.mu.Lock()
	defer a.mu.Unlock()
	key := factsKey{usageRev, usageState, jobs.Revision, meta.Revision, sideUsageRev, sideJobs.Revision}
	if a.cached != nil && a.key == key {
		return a.cached
	}

	var records, sideRecords []UsageRecord
	if a.src.Usage != nil {
		records, usageRev, usageState = a.src.Usage.usageRecords()
	}
	if side := a.src.Assistant; side != nil && side.Usage != nil {
		sideRecords, sideUsageRev, _ = side.Usage.usageRecords()
	}
	runJobsRev := jobs.Revision
	jobs.Records = append(slices.Clone(jobs.Records), sideJobs.Records...)
	jobs.Revision += sideJobs.Revision
	if a.beforeAggregate != nil {
		a.beforeAggregate()
	}
	f := BuildFacts(AnalyticsInput{
		Usage: records, AssistantUsage: sideRecords, UsageRevision: usageRev + sideUsageRev, UsageState: usageState,
		Jobs: jobs, Meta: meta,
	})
	a.builds.Add(1)
	a.cached = f
	a.key = factsKey{usageRev, usageState, runJobsRev, meta.Revision, sideUsageRev, sideJobs.Revision}
	return f
}

func (a *Analytics) usageIdentity() (uint64, UsageState) {
	if a.src.Usage == nil {
		if a.src.UsageOpenFailed {
			return 0, UsageStateUnavailable
		}
		return 0, UsageStateDisabled
	}
	return a.src.Usage.usageIdentity()
}

func (a *Analytics) assistantUsageIdentity() (uint64, UsageState) {
	if a.src.Assistant == nil || a.src.Assistant.Usage == nil {
		return 0, UsageStateDisabled
	}
	return a.src.Assistant.Usage.usageIdentity()
}

// Cheap cache check without copying the ledger.
func (s *Store) usageIdentity() (uint64, UsageState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision, s.usageState()
}

// Copies under the lock; the caller aggregates outside it.
func (s *Store) usageRecords() ([]UsageRecord, uint64, UsageState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]UsageRecord(nil), s.ledger.recs...), s.revision, s.usageState()
}

// Call with mu held.
func (s *Store) usageState() UsageState {
	if s.unavailable {
		return UsageStateUnavailable
	}
	return UsageStateOK
}
