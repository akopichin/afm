package runreport

import (
	"slices"

	"github.com/akopichin/afm/contracts/accounting"
)

// buildFacts aggregates the sources into the facts the dashboard would show for a finished run. The
// Assistant's records join the run's the way contracts/accounting/analytics_cache.go Analytics.Facts joins
// them: records are appended, the header and health stay the run's.
func buildFacts(src *Sources) *accounting.Facts {
	jobs := src.Jobs.Snapshot
	jobs.Records = append(slices.Clone(jobs.Records), src.Assistant.Journal.Snapshot.Records...)
	jobs.Revision += src.Assistant.Journal.Snapshot.Revision

	usageState := accounting.UsageStateOK
	if src.Usage.Err != nil {
		usageState = accounting.UsageStateUnavailable
	}
	return accounting.BuildFacts(accounting.AnalyticsInput{
		Usage:          src.Usage.Records,
		AssistantUsage: src.Assistant.Usage.Records,
		UsageState:     usageState,
		Jobs:           jobs,
		Meta:           src.Meta,
	})
}
