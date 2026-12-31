package runreport

import (
	"maps"
	"slices"
	"strings"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/pkg/usageview"
)

// The cost block counts invocations; analytics counts jobs.
const costUnit = "invocations"

// ok and no_data come from a readable ledger, the rest mirror the ledger source.
const (
	CostOK      = "ok"
	CostNoData  = "no_data"
	CostCorrupt = "corrupt"
	CostUnread  = "unavailable"
)

// Total is the whole ledger, so stages plus overhead is never presented as the run total.
type Cost struct {
	Unit         string         `json:"unit"`
	State        string         `json:"state"`
	Stages       []CostStage    `json:"stages"`
	Overhead     *CostLine      `json:"overhead,omitempty"`
	Unattributed *CostLine      `json:"unattributed,omitempty"`
	Total        *CostLine      `json:"total,omitempty"`
	Issues       []CostIssue    `json:"coverage_issues"`
	Rates        []CostRate     `json:"rates,omitempty"`
	Mismatches   []CostMismatch `json:"reported_vs_estimated"`
}

type CostStage struct {
	StageID string `json:"stage_id"`
	CostLine
}

type CostLine struct {
	Invocations int            `json:"invocations"`
	Metered     int            `json:"metered"`
	Unmetered   int            `json:"unmetered"`
	Unpriced    int            `json:"unpriced"`
	Models      []string       `json:"models"`
	Phases      map[string]int `json:"phases"`
	Tokens      *CostTokens    `json:"tokens,omitempty"`
	Money       *CostMoney     `json:"money,omitempty"`
}

// total = uncached input + cache read + cache writes + output.
type CostTokens struct {
	UncachedInput   uint64   `json:"uncached_input"`
	CacheRead       uint64   `json:"cache_read"`
	CacheWrite5m    uint64   `json:"cache_write_5m"`
	CacheWrite1h    uint64   `json:"cache_write_1h"`
	CacheWriteOther uint64   `json:"cache_write_other"`
	CacheWriteTotal uint64   `json:"cache_write_total"`
	Output          uint64   `json:"output"`
	ReasoningOutput uint64   `json:"reasoning_output"`
	Total           uint64   `json:"total"`
	CacheHitRatio   *float64 `json:"cache_hit_ratio"`
}

// A partial sum when some invocations are unpriced; DisplayCost marks it with "+".
type CostMoney struct {
	DisplayCost       string  `json:"display_cost"`
	Coverage          string  `json:"coverage"`
	EstimatedCostUSD  float64 `json:"estimated_cost_usd"`
	PricedInvocations int     `json:"priced_invocations"`
}

type CostIssue = accounting.CoverageIssue

type CostRate struct {
	Key    string `json:"key"`
	Source string `json:"source"`
	AsOf   string `json:"as_of,omitempty"`
}

// Amounts exist only where money is shown.
type CostMismatch struct {
	Attribution accounting.Attribution `json:"attribution"`
	Phase       string                 `json:"phase"`
	Money       *MismatchMoney         `json:"money,omitempty"`
}

// Reported is null when the provider gave none.
type MismatchMoney struct {
	ReportedUSD  *float64 `json:"reported_usd"`
	EstimatedUSD float64  `json:"estimated_usd"`
}

const mismatchWarning = "reported_cost_differs_from_estimate"

func buildCost(src *Sources, mode usageview.Mode, stageID string) *Cost {
	cost := &Cost{Unit: costUnit, State: CostOK, Stages: []CostStage{}, Issues: []CostIssue{}, Mismatches: []CostMismatch{}}
	switch src.Usage.Status.State {
	case SourceCorrupt:
		cost.State = CostCorrupt
		return cost
	case SourceUnavailable:
		cost.State = CostUnread
		return cost
	}
	recs := src.Usage.Records
	if len(recs) == 0 {
		cost.State = CostNoData
		return cost
	}

	byStage, overhead, unattributed := splitRecords(recs)
	inScope := recs
	if stageID != "" {
		// Overhead and unattributed usage are run-wide.
		inScope = byStage[stageID]
		byStage = map[string][]accounting.UsageRecord{stageID: inScope}
		overhead, unattributed = nil, nil
	}
	for _, id := range orderedStages(stageIDsOf(src.State), byStage) {
		if len(byStage[id]) > 0 {
			cost.Stages = append(cost.Stages, CostStage{StageID: id, CostLine: *costLine(byStage[id], mode)})
		}
	}
	if stageID == "" {
		cost.Total = costLine(recs, mode)
		if len(overhead) > 0 {
			cost.Overhead = costLine(overhead, mode)
		}
		if len(unattributed) > 0 {
			cost.Unattributed = costLine(unattributed, mode)
		}
	}
	var scope accounting.Ledger
	for _, r := range inScope {
		scope.Add(r)
	}
	if issues := scope.CoverageIssues(); len(issues) > 0 {
		cost.Issues = issues
	}
	if mode.HasMoney() {
		cost.Rates = ratesUsed(inScope)
	}
	cost.Mismatches = mismatches(inScope, mode)
	return cost
}

// Groups as SummaryByStage does: overhead apart, no stage and no overhead scope is unattributed.
func splitRecords(recs []accounting.UsageRecord) (byStage map[string][]accounting.UsageRecord, overhead, unattributed []accounting.UsageRecord) {
	byStage = map[string][]accounting.UsageRecord{}
	for _, r := range recs {
		attr := accounting.AttributionOf(r)
		switch attr.Kind {
		case accounting.AttrRunOverhead:
			overhead = append(overhead, r)
		case accounting.AttrStage:
			byStage[attr.StageID] = append(byStage[attr.StageID], r)
		default:
			unattributed = append(unattributed, r)
		}
	}
	return byStage, overhead, unattributed
}

// Stages the flow no longer has go last by name, so rows are stable.
func orderedStages(order []string, byStage map[string][]accounting.UsageRecord) []string {
	ids := slices.Clone(order)
	var extra []string
	for id := range byStage {
		if !slices.Contains(order, id) {
			extra = append(extra, id)
		}
	}
	slices.Sort(extra)
	return append(ids, extra...)
}

// Mirrors buildCostBundle in contracts/accounting/provider.go.
func costLine(recs []accounting.UsageRecord, mode usageview.Mode) *CostLine {
	var ledger accounting.Ledger
	phases := map[string]int{}
	for _, r := range recs {
		ledger.Add(r)
		phases[r.Phase]++
	}
	cv := accounting.BuildCostView(ledger.RunSummary(), phases)
	line := &CostLine{
		Invocations: cv.Metered + cv.Unmetered, Metered: cv.Metered, Unmetered: cv.Unmetered, Unpriced: cv.Unpriced,
		Models: sortedModels(cv.Models), Phases: cv.Phases,
	}
	if mode.HasTokens() {
		line.Tokens = &CostTokens{
			UncachedInput: cv.UncachedInput, CacheRead: cv.CacheRead, CacheWrite5m: cv.CacheWrite5m,
			CacheWrite1h: cv.CacheWrite1h, CacheWriteOther: cv.CacheWriteOther, CacheWriteTotal: cv.CacheWriteTotal,
			Output: cv.Output, ReasoningOutput: cv.ReasoningOutput, Total: cv.TotalTokens, CacheHitRatio: cv.CacheHitRatio,
		}
	}
	if mode.HasMoney() {
		line.Money = &CostMoney{
			DisplayCost: cv.DisplayCost, Coverage: cv.Coverage, EstimatedCostUSD: cv.EstimatedCostUSD,
			PricedInvocations: cv.PricedInvocations,
		}
	}
	return line
}

func ratesUsed(recs []accounting.UsageRecord) []CostRate {
	byKey := map[string]CostRate{}
	for _, r := range recs {
		if r.Metered && r.Priced && r.Rate != nil {
			byKey[r.Rate.Key] = CostRate{Key: r.Rate.Key, Source: r.Rate.Source, AsOf: r.Rate.AsOf}
		}
	}
	rates := make([]CostRate, 0, len(byKey))
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		rates = append(rates, byKey[key])
	}
	return rates
}

func mismatches(recs []accounting.UsageRecord, mode usageview.Mode) []CostMismatch {
	out := []CostMismatch{}
	for _, r := range recs {
		if !slices.Contains(r.Warnings, mismatchWarning) {
			continue
		}
		item := CostMismatch{Attribution: accounting.AttributionOf(r), Phase: r.Phase}
		if mode.HasMoney() {
			item.Money = &MismatchMoney{ReportedUSD: r.ReportedCostUSD, EstimatedUSD: r.EstimatedCostUSD}
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(a, b CostMismatch) int {
		if c := strings.Compare(a.Attribution.Label(), b.Attribution.Label()); c != 0 {
			return c
		}
		return strings.Compare(a.Phase, b.Phase)
	})
	return out
}

func sortedModels(models []string) []string {
	out := slices.Clone(models)
	if out == nil {
		out = []string{}
	}
	slices.Sort(out)
	return out
}
