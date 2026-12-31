package accounting

import (
	"fmt"
	"slices"
	"strings"
)

// StageInfo keeps accounting independent of state.
type StageInfo struct {
	Status string
	// Pre-formatted by the caller (e.g. "12m34s"); "" when unknown.
	Duration string
}

// Missing-usage reasons go into the Markdown so a redirected report stays self-contained.
type RenderState int

const (
	// RenderNormal is the full report; a nil or empty ledger gives "No usage data".
	RenderNormal RenderState = iota
	// RenderCorrupt: a complete line failed to parse; led is nil.
	RenderCorrupt
	// RenderUnreadable: usage.jsonl could not be read; must not be called corrupt.
	RenderUnreadable
)

// RenderMarkdown renders the cost/usage report of one run.
func RenderMarkdown(runName string, stages map[string]StageInfo, led *Ledger, state RenderState, showMoney bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Cost report: %s\n\n", runName)

	switch state {
	case RenderCorrupt:
		renderStageStatusOnly(&b, stages)
		b.WriteString("> Cost unavailable — usage ledger is corrupt; token and cost totals are omitted.\n")
		return b.String()
	case RenderUnreadable:
		renderStageStatusOnly(&b, stages)
		b.WriteString("> Cost unavailable — cannot read the usage ledger; totals omitted.\n")
		return b.String()
	}

	if led == nil || len(led.Records()) == 0 {
		renderStageStatusOnly(&b, stages)
		b.WriteString("No usage data.\n")
		return b.String()
	}

	recs := led.Records()
	renderStagesTable(&b, recs, led.SummaryByStage(), stages, showMoney)
	renderOverhead(&b, recs, showMoney)
	renderTotal(&b, led.RunSummary(), showMoney)
	renderCoverage(&b, recs, showMoney)

	return b.String()
}

func renderStageStatusOnly(b *strings.Builder, stages map[string]StageInfo) {
	b.WriteString("## Stages\n\n")
	if len(stages) == 0 {
		b.WriteString("No stages recorded.\n\n")
		return
	}

	ids := make([]string, 0, len(stages))
	for id := range stages {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	b.WriteString("| Stage | Status (duration) |\n")
	b.WriteString("|---|---|\n")
	for _, id := range ids {
		fmt.Fprintf(b, "| %s | %s |\n", id, statusAndDuration(stages[id]))
	}
	b.WriteString("\n")
}

func renderStagesTable(b *strings.Builder, recs []UsageRecord, byStage map[string]Summary, stages map[string]StageInfo, showMoney bool) {
	b.WriteString("## Stages\n\n")
	if len(byStage) == 0 {
		b.WriteString("No per-stage usage recorded.\n\n")
		return
	}

	ids := make([]string, 0, len(byStage))
	for id := range byStage {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	if showMoney {
		b.WriteString("| Stage | Phases (invocations) | Model(s) | Uncached In | Cache Read | Cache Write | Output | Total Tokens | Est. Cost | Status (duration) |\n")
		b.WriteString("|---|---|---|---|---|---|---|---|---|---|\n")
	} else {
		b.WriteString("| Stage | Phases (invocations) | Model(s) | Uncached In | Cache Read | Cache Write | Output | Total Tokens | Status (duration) |\n")
		b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	}
	for _, id := range ids {
		sum := byStage[id]
		if showMoney {
			fmt.Fprintf(b, "| %s | %s | %s | %d | %d | %d | %d | %d | %s | %s |\n",
				id, phaseCounts(recs, id), joinModels(sum.Models),
				sum.Tokens.UncachedInput, sum.Tokens.CacheRead, sum.Tokens.CacheWriteTotal(),
				sum.Tokens.Output, sum.Tokens.Total(), DisplayCost(sum), statusAndDuration(stages[id]),
			)
		} else {
			fmt.Fprintf(b, "| %s | %s | %s | %d | %d | %d | %d | %d | %s |\n",
				id, phaseCounts(recs, id), joinModels(sum.Models),
				sum.Tokens.UncachedInput, sum.Tokens.CacheRead, sum.Tokens.CacheWriteTotal(),
				sum.Tokens.Output, sum.Tokens.Total(), statusAndDuration(stages[id]),
			)
		}
	}
	b.WriteString("\n")
}

func statusAndDuration(info StageInfo) string {
	status := info.Status
	if status == "" {
		status = dashUnknown
	}
	if info.Duration == "" {
		return status
	}
	return fmt.Sprintf("%s (%s)", status, info.Duration)
}

func phaseCounts(recs []UsageRecord, stageID string) string {
	counts := map[string]int{}
	for _, r := range recs {
		if r.StageID != stageID {
			continue
		}
		counts[r.Phase]++
	}
	if len(counts) == 0 {
		return dashUnknown
	}
	phases := make([]string, 0, len(counts))
	for p := range counts {
		phases = append(phases, p)
	}
	slices.Sort(phases)
	parts := make([]string, 0, len(phases))
	for _, p := range phases {
		parts = append(parts, fmt.Sprintf("%s×%d", p, counts[p]))
	}
	return strings.Join(parts, ", ")
}

func joinModels(models []string) string {
	if len(models) == 0 {
		return dashUnknown
	}
	sorted := append([]string(nil), models...)
	slices.Sort(sorted)
	return strings.Join(sorted, ", ")
}

func renderOverhead(b *strings.Builder, recs []UsageRecord, showMoney bool) {
	b.WriteString("## Run overhead\n\n")

	var overhead []UsageRecord
	for _, r := range recs {
		if r.Scope == ScopeRunOverhead {
			overhead = append(overhead, r)
		}
	}
	if len(overhead) == 0 {
		b.WriteString("None.\n\n")
		return
	}

	sum := summarize(overhead)
	if showMoney {
		fmt.Fprintf(b, "Invocations: %d (%s). Tokens: %d total (uncached in %d, cache read %d, cache write %d, output %d). Estimated cost: %s.\n\n",
			len(overhead), phaseCounts(overhead, ""),
			sum.Tokens.Total(), sum.Tokens.UncachedInput, sum.Tokens.CacheRead, sum.Tokens.CacheWriteTotal(), sum.Tokens.Output,
			DisplayCost(sum))
	} else {
		fmt.Fprintf(b, "Invocations: %d (%s). Tokens: %d total (uncached in %d, cache read %d, cache write %d, output %d).\n\n",
			len(overhead), phaseCounts(overhead, ""),
			sum.Tokens.Total(), sum.Tokens.UncachedInput, sum.Tokens.CacheRead, sum.Tokens.CacheWriteTotal(), sum.Tokens.Output)
	}
}

func renderTotal(b *strings.Builder, run Summary, showMoney bool) {
	b.WriteString("## Total\n\n")
	if showMoney {
		fmt.Fprintf(b, "Tokens: %d total. Estimated cost: %s.\n\n", run.Tokens.Total(), DisplayCost(run))
	} else {
		fmt.Fprintf(b, "Tokens: %d total.\n\n", run.Tokens.Total())
	}
}

func renderCoverage(b *strings.Builder, recs []UsageRecord, showMoney bool) {
	b.WriteString("## Coverage and pricing\n\n")

	var mismatched []UsageRecord
	rates := map[string]RateSnapshot{}
	for _, r := range recs {
		if r.Metered && r.Priced && r.Rate != nil {
			rates[r.Rate.Key] = *r.Rate
		}
		if recordHasWarning(r, "reported_cost_differs_from_estimate") {
			mismatched = append(mismatched, r)
		}
	}

	// Same grouping as the dashboard cost tab, so report and API total gaps alike.
	var unmetered, unpriced []CoverageIssue
	for _, issue := range aggregateIssues(recs) {
		switch issue.Kind {
		case IssueKindUnmetered:
			unmetered = append(unmetered, issue)
		case IssueKindUnpriced:
			unpriced = append(unpriced, issue)
		default:
		}
	}

	if len(rates) == 0 && len(unmetered) == 0 && len(unpriced) == 0 && len(mismatched) == 0 {
		b.WriteString("Every invocation was metered and priced; no reported/estimated mismatches.\n")
		return
	}

	if len(rates) > 0 {
		b.WriteString("Rates used:\n\n")
		keys := make([]string, 0, len(rates))
		for k := range rates {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			rs := rates[k]
			asOf := rs.AsOf
			if asOf == "" {
				asOf = dashUnknown
			}
			fmt.Fprintf(b, "- `%s` (source: %s, as of: %s)\n", k, rs.Source, asOf)
		}
		b.WriteString("\n")
	}

	if len(unmetered) > 0 {
		b.WriteString("Unmetered invocations:\n\n")
		for _, issue := range unmetered {
			reason := issue.Reason
			if reason == "" {
				reason = "no reason recorded"
			}
			fmt.Fprintf(b, "- %s/%s: %s (×%d)\n", issue.Attribution.Label(), issue.Phase, reason, issue.Count)
		}
		b.WriteString("\n")
	}

	if len(unpriced) > 0 {
		b.WriteString("Unpriced invocations (metered, no rate resolved):\n\n")
		for _, issue := range unpriced {
			model := issue.Model
			if model == "" {
				model = "unknown model"
			}
			fmt.Fprintf(b, "- %s/%s: channel=%s model=%s (×%d)\n", issue.Attribution.Label(), issue.Phase, issue.Channel, model, issue.Count)
		}
		b.WriteString("\n")
	}

	if len(mismatched) > 0 {
		b.WriteString("Reported vs. estimated cost mismatches:\n\n")
		for _, r := range sortedByStagePhase(mismatched) {
			// showMoney=false всё равно сообщает о факте расхождения (и его
			// warning-токене), но без денежных сумм.
			if showMoney {
				reported := dashUnknown
				if r.ReportedCostUSD != nil {
					reported = FormatUSD(*r.ReportedCostUSD, true)
				}
				fmt.Fprintf(b, "- %s/%s: reported %s vs. estimated %s (reported_cost_differs_from_estimate)\n",
					recordLabel(r), r.Phase, reported, FormatUSD(r.EstimatedCostUSD, true))
			} else {
				fmt.Fprintf(b, "- %s/%s: reported cost differs from estimate (reported_cost_differs_from_estimate)\n",
					recordLabel(r), r.Phase)
			}
		}
		b.WriteString("\n")
	}
}

func recordHasWarning(rec UsageRecord, target string) bool {
	for _, w := range rec.Warnings {
		if w == target {
			return true
		}
	}
	return false
}

func recordLabel(r UsageRecord) string {
	if r.Scope == ScopeRunOverhead {
		return "run_overhead"
	}
	if r.StageID == "" {
		return dashUnknown
	}
	return r.StageID
}

func sortedByStagePhase(recs []UsageRecord) []UsageRecord {
	out := append([]UsageRecord(nil), recs...)
	slices.SortStableFunc(out, func(a, b UsageRecord) int {
		if a.StageID != b.StageID {
			return strings.Compare(a.StageID, b.StageID)
		}
		return strings.Compare(a.Phase, b.Phase)
	})
	return out
}
