package server

import (
	"net/http"
	"time"

	"github.com/akopichin/afm/pkg/usageview"
)

// Wire contract of GET /api/usage/analytics, kept in sync with testdata/usage-analytics. null is unknown, 0 is measured.
// Money and tokens are optional objects ForMode drops, so hidden ones have no key at any depth.

type UsageAnalyticsMode = usageview.Mode

const (
	UsageModeFull     = usageview.ModeFull
	UsageModeNoMoney  = usageview.ModeNoMoney
	UsageModeTimeOnly = usageview.ModeTimeOnly
)

type UsageMetric = usageview.Metric

const (
	UsageMetricCost      = usageview.MetricCost
	UsageMetricAgentTime = usageview.MetricAgentTime
	UsageMetricTokens    = usageview.MetricTokens
)

type (
	UsageView  string
	UsageGroup string
	UsageScope string
	UsageSort  = usageview.Sort
	UsageDir   string
)

const (
	UsageViewBreakdown UsageView = "breakdown"
	UsageViewJobs      UsageView = "jobs"
	UsageViewCharts    UsageView = "charts"

	UsageGroupModel UsageGroup = "model"
	UsageGroupAgent UsageGroup = "agent"

	UsageScopeAll          UsageScope = "all"
	UsageScopeStage        UsageScope = "stage"
	UsageScopeRunWide      UsageScope = "run_wide"
	UsageScopeUnattributed UsageScope = "unattributed"

	UsageSortCost    = usageview.SortCost
	UsageSortTokens  = usageview.SortTokens
	UsageSortTime    = usageview.SortTime
	UsageSortJobs    = usageview.SortJobs
	UsageSortName    = usageview.SortName
	UsageSortModel   = usageview.SortModel
	UsageSortStarted = usageview.SortStarted

	UsageDirAsc  UsageDir = "asc"
	UsageDirDesc UsageDir = "desc"
)

type (
	UsageHealth       = usageview.Health
	UsageCompleteness = usageview.Completeness
	UsageCoverage     = usageview.Coverage
	UsageMetrics      = usageview.Metrics
	UsageSpend        = usageview.Spend
	UsageTime         = usageview.Time
	UsageTokens       = usageview.Tokens
	UsageTokenCounts  = usageview.TokenCounts
	UsageMoney        = usageview.Money
	UsageAgent        = usageview.Agent
	UsageModelRef     = usageview.ModelRef
	UsageStageRef     = usageview.StageRef
	UsageScopes       = usageview.Scopes
	UsageCatalog      = usageview.Catalog
	UsageRow          = usageview.Row
	UsageJob          = usageview.Job
	UsageTimeline     = usageview.Timeline
	UsageInterval     = usageview.Interval
)

const (
	UsageStoreOK     = usageview.StoreOK
	UsageStoreAbsent = usageview.StoreAbsent

	UsageCoveragePartial = usageview.CoveragePartial
	UsageCoverageUnknown = usageview.CoverageUnknown

	UsageAgentStage     = usageview.AgentStage
	UsageAgentHelper    = usageview.AgentHelper
	UsageAgentVerify    = usageview.AgentVerify
	UsageAgentAssistant = usageview.AgentAssistant
	UsageAgentUnknown   = usageview.AgentUnknown

	UsageSourceObserved = usageview.SourceObserved
	UsageSourceHint     = usageview.SourceHint
	UsageSourceLegacy   = usageview.SourceLegacy

	UsageModelSingle  = usageview.ModelSingle
	UsageModelUnknown = usageview.ModelUnknown

	UsageJobRunning     = usageview.JobRunning
	UsageJobOK          = usageview.JobOK
	UsageJobInterrupted = usageview.JobInterrupted
)

// Revision is opaque, compared for equality. Models and Agents leave the Assistant out, in every mode.
type UsageAnalyticsStatus struct {
	Revision string             `json:"revision"`
	Mode     UsageAnalyticsMode `json:"mode"`
	Models   int                `json:"models"`
	Agents   int                `json:"agents"`
}

// View says which of Breakdown, Jobs and Charts is set.
type UsageAnalytics struct {
	View         UsageView          `json:"view"`
	AsOf         time.Time          `json:"as_of"`
	Revision     string             `json:"revision"`
	Mode         UsageAnalyticsMode `json:"mode"`
	Metrics      []UsageMetric      `json:"metrics"`
	Health       UsageHealth        `json:"health"`
	Completeness UsageCompleteness  `json:"completeness"`
	// The client drops answers that differ from its current state.
	Query UsageQuery `json:"query"`
	// Totals leave out outside_run_total agents (the Assistant), so unfiltered totals equal the run total.
	Totals          UsageMetrics  `json:"totals"`
	OutsideRunTotal *UsageMetrics `json:"outside_run_total,omitempty"`
	// Ignores the filters: the source for filter menus and model colors.
	Catalog UsageCatalog `json:"catalog"`

	Breakdown *UsageBreakdown `json:"breakdown,omitempty"`
	Jobs      *UsageJobsPage  `json:"jobs,omitempty"`
	Charts    *UsageCharts    `json:"charts,omitempty"`
}

// Limit is set for jobs only.
type UsageQuery struct {
	View    UsageView  `json:"view"`
	Group   UsageGroup `json:"group"`
	Scope   UsageScope `json:"scope"`
	StageID string     `json:"stage_id,omitempty"`
	Agent   string     `json:"agent,omitempty"`
	Model   string     `json:"model,omitempty"`
	Sort    UsageSort  `json:"sort"`
	Dir     UsageDir   `json:"dir"`
	Limit   int        `json:"limit,omitempty"`
}

type UsageBreakdown struct {
	Group UsageGroup `json:"group"`
	Rows  []UsageRow `json:"rows"`
}

const (
	UsageFocusFound       = "found"
	UsageFocusFilteredOut = "filtered_out"
	UsageFocusNotFound    = "not_found"
)

// Index is the job's 0-based position in the sorted, filtered list.
type UsageFocus struct {
	Status string `json:"status"`
	JobID  string `json:"job_id"`
	Index  *int   `json:"index,omitempty"`
}

// Total includes jobs of agents outside the run total.
type UsageJobsPage struct {
	Items      []UsageJob  `json:"items"`
	Total      int         `json:"total"`
	Limit      int         `json:"limit"`
	NextCursor string      `json:"next_cursor,omitempty"`
	PrevCursor string      `json:"prev_cursor,omitempty"`
	Focus      *UsageFocus `json:"focus,omitempty"`
}

type UsageCharts struct {
	Group      UsageGroup    `json:"group"`
	Comparison []UsageRow    `json:"comparison"`
	Timeline   UsageTimeline `json:"timeline"`
}

type UsageErrorCode string

const (
	UsageErrorInvalidParam UsageErrorCode = "invalid_param"
	UsageErrorStaleCursor  UsageErrorCode = "stale_cursor"
)

func (c UsageErrorCode) HTTPStatus() int {
	if c == UsageErrorStaleCursor {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

type UsageAnalyticsError struct {
	Code    UsageErrorCode `json:"code"`
	Message string         `json:"message"`
}

// Returns a copy, so a cached response can serve every mode.
func (r UsageAnalytics) ForMode(mode UsageAnalyticsMode) UsageAnalytics {
	r.Mode = mode
	r.Metrics = mode.Metrics()
	r.Health = r.Health.ForMode(mode)
	r.Completeness = r.Completeness.ForMode(mode)
	r.Totals = r.Totals.ForMode(mode)
	if r.OutsideRunTotal != nil {
		outside := r.OutsideRunTotal.ForMode(mode)
		r.OutsideRunTotal = &outside
	}
	if r.Breakdown != nil {
		breakdown := *r.Breakdown
		breakdown.Rows = usageview.RowsForMode(breakdown.Rows, mode)
		r.Breakdown = &breakdown
	}
	if r.Jobs != nil {
		page := *r.Jobs
		page.Items = usageview.JobsForMode(page.Items, mode)
		r.Jobs = &page
	}
	if r.Charts != nil {
		charts := *r.Charts
		charts.Comparison = usageview.RowsForMode(charts.Comparison, mode)
		r.Charts = &charts
	}
	return r
}
