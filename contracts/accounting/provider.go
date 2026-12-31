package accounting

// Health says whether the Store itself can be trusted (not Coverage).
type Health string

const (
	HealthOK          Health = "ok"
	HealthUnavailable Health = "unavailable"
)

// CostBundle holds cached cost views.
type CostBundle struct {
	Stages   map[string]*CostView
	Run      *CostView
	Overhead *CostView
	Issues   []CoverageIssue
	Health   Health
	HasData  bool

	builtAt uint64
}

// CostProvider exposes cost snapshots.
type CostProvider interface {
	CostSnapshot() CostBundle
}

// StaticUnavailable returns a provider that always reports "unavailable".
func StaticUnavailable() CostProvider { return staticUnavailableProvider{} }

type staticUnavailableProvider struct{}

func (staticUnavailableProvider) CostSnapshot() CostBundle {
	return CostBundle{Health: HealthUnavailable, HasData: false}
}

// CostSnapshot returns the cached cost bundle of the run.
func (s *Store) CostSnapshot() CostBundle {
	s.mu.Lock()
	if s.cachedBundle != nil && s.cachedRevision == s.revision {
		b := cloneBundle(*s.cachedBundle)
		s.mu.Unlock()
		return b
	}
	recs := append([]UsageRecord(nil), s.ledger.recs...)
	unavailable := s.unavailable
	rev := s.revision
	s.mu.Unlock()

	// Aggregate outside the lock so Append does not wait.
	tmp := &Ledger{recs: recs}
	byStage := tmp.SummaryByStage()
	run := tmp.RunSummary()

	built := buildCostBundle(recs, byStage, run, unavailable, rev)

	s.mu.Lock()
	// A concurrent change makes this bundle stale: do not cache it.
	if rev == s.revision {
		cached := built
		s.cachedBundle = &cached
		s.cachedRevision = rev
	}
	s.mu.Unlock()

	return cloneBundle(built)
}

func buildCostBundle(recs []UsageRecord, byStage map[string]Summary, run Summary, unavailable bool, rev uint64) CostBundle {
	health := HealthOK
	if unavailable {
		health = HealthUnavailable
	}

	bundle := CostBundle{
		Health:  health,
		HasData: len(recs) > 0,
		builtAt: rev,
	}
	if !bundle.HasData {
		return bundle
	}

	stagePhases := make(map[string]map[string]int, len(byStage))
	overheadPhases := make(map[string]int)
	runPhases := make(map[string]int)
	var overheadRecs []UsageRecord

	for _, r := range recs {
		runPhases[r.Phase]++
		switch {
		case r.Scope == ScopeRunOverhead:
			overheadPhases[r.Phase]++
			overheadRecs = append(overheadRecs, r)
		case r.StageID != "":
			m := stagePhases[r.StageID]
			if m == nil {
				m = make(map[string]int)
				stagePhases[r.StageID] = m
			}
			m[r.Phase]++
		default:
			// Unattributed records count only toward the run.
		}
	}

	stages := make(map[string]*CostView, len(byStage))
	for id, sum := range byStage {
		stages[id] = BuildCostView(sum, stagePhases[id])
	}
	bundle.Stages = stages
	bundle.Run = BuildCostView(run, runPhases)

	if len(overheadRecs) > 0 {
		bundle.Overhead = BuildCostView(summarize(overheadRecs), overheadPhases)
	}

	bundle.Issues = aggregateIssues(recs)
	return bundle
}

func cloneBundle(b CostBundle) CostBundle {
	clone := b
	if b.Stages != nil {
		stages := make(map[string]*CostView, len(b.Stages))
		for k, v := range b.Stages {
			stages[k] = cloneCostView(v)
		}
		clone.Stages = stages
	}
	clone.Run = cloneCostView(b.Run)
	clone.Overhead = cloneCostView(b.Overhead)
	if b.Issues != nil {
		clone.Issues = append([]CoverageIssue(nil), b.Issues...)
	}
	return clone
}

func cloneCostView(v *CostView) *CostView {
	if v == nil {
		return nil
	}
	clone := *v
	if v.Models != nil {
		clone.Models = append([]string(nil), v.Models...)
	}
	if v.Phases != nil {
		phases := make(map[string]int, len(v.Phases))
		for k, n := range v.Phases {
			phases[k] = n
		}
		clone.Phases = phases
	}
	if v.CacheHitRatio != nil {
		ratio := *v.CacheHitRatio
		clone.CacheHitRatio = &ratio
	}
	return &clone
}
