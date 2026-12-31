package accounting

import (
	"slices"
	"time"

	"github.com/akopichin/afm/contracts/agentjobs"
)

// StageSnapshot is one stage's time and tokens at a terminal transition, for the lifecycle hook. No money.
type StageSnapshot struct {
	AsOf          time.Time
	UsageRevision uint64
	JobsRevision  uint64
	Jobs          StageJobs
	Usage         StageUsage
}

// StageJobs counts AI jobs of the stage and its helpers. Known false: the journal cannot count.
// Complete only when nothing running, interrupted or unrecorded can still change it.
type StageJobs struct {
	Known       bool
	Count       int
	Active      int
	Measured    int
	UnknownTime int
	DurationMS  int64
	Complete    bool
	Reasons     []string
}

// StageUsage sums finished jobs' tokens. Tokens nil means unknown; an honest zero is non-nil with no counts.
type StageUsage struct {
	Health    Health
	Coverage  Coverage
	Metered   int
	Unmetered int
	Pending   int
	Tokens    *Tokens
	Reasons   []string
}

// StageSnapshot freezes the stage as of at: a job not ended by then is active, its usage left out.
// pendingStart flags unpublished helper work.
func (f *Facts) StageSnapshot(stageID string, at time.Time, pendingStart bool) StageSnapshot {
	snap := StageSnapshot{AsOf: at, UsageRevision: f.usageRev, JobsRevision: f.jobsRev}
	jobGaps := f.coverageGaps(f.stageByID[stageID])

	var tokens Tokens
	var counted int
	for i := range f.entries {
		e := &f.entries[i]
		// Usage of an unjoined job was published after the freeze; legacy usage without a job ID is taken by its fields.
		if e.stageID != stageID || e.unjoined {
			continue
		}
		active := false
		if e.kind == entryJob {
			if e.at.After(at) {
				continue
			}
			snap.Jobs.Count++
			switch {
			case !e.endedAt.IsZero() && !e.endedAt.After(at):
				snap.Jobs.Measured++
				snap.Jobs.DurationMS += *e.durationMS
			case e.running || !e.endedAt.IsZero():
				snap.Jobs.Active++
				active = true
			default:
				snap.Jobs.UnknownTime++
			}
		}
		if active {
			snap.Usage.Pending++
			continue
		}
		switch e.tokenState() {
		case tokensMetered:
			snap.Usage.Metered++
			tokens = tokens.Add(e.usage.tokens)
			counted++
		case tokensUnmetered:
			snap.Usage.Unmetered++
			counted++
		default: // pending and none add nothing to a frozen picture
		}
	}

	snap.Jobs.Reasons = slices.Clone(jobGaps)
	if snap.Jobs.Active > 0 {
		snap.Jobs.Reasons = append(snap.Jobs.Reasons, ReasonActiveJobs)
	}
	if snap.Jobs.UnknownTime > 0 {
		snap.Jobs.Reasons = append(snap.Jobs.Reasons, ReasonInterruptedJob)
	}
	if pendingStart {
		snap.Jobs.Reasons = append(snap.Jobs.Reasons, ReasonPendingStart)
	}
	snap.Jobs.Known = !slices.Contains(jobGaps, agentjobs.GapLegacyJournal) && !slices.Contains(jobGaps, agentjobs.GapJobsStoreUnavailable)
	snap.Jobs.Complete = snap.Jobs.Known && len(snap.Jobs.Reasons) == 0

	f.fillStageUsage(&snap.Usage, tokens, counted, jobGaps, pendingStart)
	return snap
}

// An unknown start counts as starting before recording_started_at.
func (f *Facts) coverageGaps(st StageMeta) []string {
	gaps := agentjobs.CoverageGaps(f.journal, st.StartedAt, true)
	if st.StartUnknown && !f.legacyJournal() && !slices.Contains(gaps, agentjobs.GapStartedBeforeRecording) {
		gaps = append(gaps, agentjobs.GapStartedBeforeRecording)
	}
	return gaps
}

// Zero finished entries is a proven zero only if the journal vouches no job started and none is about to.
func (f *Facts) fillStageUsage(u *StageUsage, tokens Tokens, counted int, jobGaps []string, pendingStart bool) {
	u.Health = HealthOK
	if reasons := f.usageReasons(); len(reasons) > 0 {
		u.Health, u.Coverage, u.Reasons = HealthUnavailable, CoverageNone, reasons
		return
	}
	if u.Unmetered > 0 {
		u.Reasons = append(u.Reasons, ReasonUnmeteredJob)
	}
	if u.Pending > 0 {
		u.Reasons = append(u.Reasons, ReasonPendingUsage)
	}
	if pendingStart {
		u.Reasons = append(u.Reasons, ReasonPendingStart)
	}
	waiting := u.Pending > 0 || pendingStart
	switch {
	case counted == 0 && !waiting && len(jobGaps) > 0:
		u.Coverage, u.Reasons = CoverageNone, slices.Clone(jobGaps)
		return
	case counted == 0 && waiting:
		u.Coverage = CoverageNone
	case u.Metered > 0 && u.Unmetered == 0 && !waiting:
		u.Coverage = CoverageFull
	case u.Metered > 0:
		u.Coverage = CoveragePartial
	case counted == 0:
		u.Coverage = CoverageFull
	default:
		u.Coverage = CoverageNone
	}
	u.Tokens = &tokens
}
