// Package usageview is the wire form of the accounting read model shared by the HTTP API and the offline report.
package usageview

// Everywhere null means unknown and 0 means measured zero; a mode that hides money or tokens has no such key.

type Mode string

const (
	ModeFull     Mode = "full"
	ModeNoMoney  Mode = "no_money"
	ModeTimeOnly Mode = "time_only"
)

// Agent time is measured even with accounting off.
func ModeFor(accountingEnabled, showMoney bool) Mode {
	switch {
	case !accountingEnabled:
		return ModeTimeOnly
	case showMoney:
		return ModeFull
	default:
		return ModeNoMoney
	}
}

func (m Mode) HasMoney() bool  { return m == ModeFull }
func (m Mode) HasTokens() bool { return m != ModeTimeOnly }

type Metric string

const (
	MetricCost      Metric = "cost"
	MetricAgentTime Metric = "agent_time"
	MetricTokens    Metric = "tokens"
)

// In the order the client shows them.
func (m Mode) Metrics() []Metric {
	metrics := make([]Metric, 0, 3)
	if m.HasMoney() {
		metrics = append(metrics, MetricCost)
	}
	metrics = append(metrics, MetricAgentTime)
	if m.HasTokens() {
		metrics = append(metrics, MetricTokens)
	}
	return metrics
}

type Sort string

const (
	SortCost    Sort = "cost"
	SortTokens  Sort = "tokens"
	SortTime    Sort = "time" // agent time in breakdown rows, duration in jobs
	SortJobs    Sort = "jobs"
	SortName    Sort = "name"
	SortModel   Sort = "model"
	SortStarted Sort = "started"
)

// The endpoint answers 400 for a sort the mode cannot serve.
func (m Mode) AllowsSort(sort Sort) bool {
	switch sort {
	case SortCost:
		return m.HasMoney()
	case SortTokens:
		return m.HasTokens()
	default:
		return true
	}
}

// An unset or unknown mode must not expose more than the least permissive one.
func (m Mode) OrClosed() Mode {
	switch m {
	case ModeFull, ModeNoMoney, ModeTimeOnly:
		return m
	default:
		return ModeTimeOnly
	}
}
