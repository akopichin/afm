package agentjobs

import (
	"slices"
	"time"
)

const (
	GapLegacyJournal          = "legacy_journal"
	GapStartedBeforeRecording = "started_before_recording"
	GapJobsStoreUnavailable   = "jobs_store_unavailable"
	GapUsageStoreUnavailable  = "usage_store_unavailable"
)

// CoverageGaps: empty means proven; zero stageStart means never started.
// Any unhealthy journal is a gap, since a skipped line could be the stage's job.
func CoverageGaps(snap Snapshot, stageStart time.Time, usageHealthy bool) []string {
	var gaps []string
	legacy := slices.Contains(snap.Health.Reasons, ReasonNoJournal)
	if legacy {
		gaps = append(gaps, GapLegacyJournal)
	} else if snap.Health.Status != HealthOK {
		gaps = append(gaps, GapJobsStoreUnavailable)
	}
	if !legacy && !stageStart.IsZero() && stageStart.Before(snap.Header.RecordingStartedAt) {
		gaps = append(gaps, GapStartedBeforeRecording)
	}
	if !usageHealthy {
		gaps = append(gaps, GapUsageStoreUnavailable)
	}
	return gaps
}
