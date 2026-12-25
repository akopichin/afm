package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
	"github.com/akopichin/afm/pkg/server"
)

// stageSummary is the compact per-stage line of the status; the dashboard-only fields stay out.
type stageSummary struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name,omitempty"`
	Status     state.StageStatus      `json:"status"`
	PausedFrom state.StageStatus      `json:"paused_from,omitempty"`
	Verify     string                 `json:"verify,omitempty"`
	Quota      *stagestatus.QuotaView `json:"quota,omitempty"`
	// PreCompletion and PreCompletionBlocked repeat the dashboard projection of the review round.
	PreCompletion        *stagestatus.PreCompletionView `json:"pre_completion,omitempty"`
	PreCompletionBlocked bool                           `json:"pre_completion_blocked,omitempty"`
	Artifacts            []artifactRef                  `json:"artifacts,omitempty"`
	// StagesFrom marks an insertion point, listed only while it stands: it has no agent to talk to.
	StagesFrom string `json:"stages_from,omitempty"`
}

// statusResult is the body of afm_run_status and of the status resource.
type statusResult struct {
	RunID    string `json:"run_id"`
	FlowName string `json:"flow_name,omitempty"`
	// Cursor is what afm_run_wait takes to block until something changes.
	Cursor string `json:"cursor"`
	// LastSeq is the journal position; it pages afm_events_read and says nothing about attention.
	LastSeq uint64 `json:"last_seq"`
	attentionModel
	Stages []stageSummary `json:"stages"`
	Cost   costSummary    `json:"cost"`
	// Permissions lists the write groups this endpoint was started with; reading is always on.
	Permissions []Group `json:"permissions"`
}

// costSummary reports tokens always and money only when the run shows it. Anything unknown is null, never 0.
type costSummary struct {
	Health   string       `json:"health"`
	HasData  bool         `json:"has_data"`
	Coverage string       `json:"coverage,omitempty"`
	Tokens   *tokenTotals `json:"tokens"`
	// CostUSD is absent unless accounting.show_money is on; then it is null until an invocation was priced. It is
	// an interface so a hidden field (nil) differs from a visible unknown one (a nil *float64, serialized null).
	CostUSD any `json:"estimated_cost_usd,omitempty"`
	// Issues counts coverage problems; they explain a partial or missing figure.
	Issues int `json:"coverage_issues"`
}

type tokenTotals struct {
	Total         uint64 `json:"total"`
	UncachedInput uint64 `json:"uncached_input"`
	CacheRead     uint64 `json:"cache_read"`
	CacheWrite    uint64 `json:"cache_write"`
	Output        uint64 `json:"output"`
}

// buildStatus reads the run once and derives every part of the status from that one snapshot.
func (s *Service) buildStatus(ctx context.Context) (statusResult, error) {
	rs := s.cfg.Reader.Snapshot()
	var bundle accounting.CostBundle
	if s.cfg.Cost != nil {
		bundle = s.cfg.Cost.CostSnapshot()
	}
	configs := s.stageConfigs()
	attention, err := s.buildAttention(ctx, rs, configs)
	if err != nil {
		return statusResult{}, err
	}
	res := statusResult{
		RunID:          s.runID,
		FlowName:       rs.FlowName,
		Cursor:         s.cursorOf(attention),
		LastSeq:        rs.LastSeq,
		attentionModel: attention,
		Stages:         s.stageSummaries(rs, configs),
		Cost:           s.costOf(bundle),
		Permissions:    s.cfg.Groups.Names(),
	}
	if res.Permissions == nil {
		res.Permissions = []Group{}
	}
	return res, nil
}

func (s *Service) stageConfigs() map[string]server.StageConfig {
	if s.cfg.Stages == nil {
		return nil
	}
	return s.cfg.Stages.StageConfigs()
}

func (s *Service) stageSummaries(rs state.RunState, configs map[string]server.StageConfig) []stageSummary {
	dependsOn := make(map[string][]string, len(configs))
	for id, cfg := range configs {
		dependsOn[id] = cfg.DependsOn
	}
	verifies := stagestatus.LatestVerify(s.cfg.RunDir)
	order := stagestatus.Order(rs.StageOrder, dependsOn)
	out := make([]stageSummary, 0, len(order))
	for _, id := range order {
		cfg := configs[id]
		facts := stagestatus.Project(rs, id, stagestatus.Settings{
			Name:                     cfg.Name,
			PreCompletionMaxFailures: cfg.PreCompletionMaxFailures,
			StagesFrom:               cfg.StagesFrom,
		})
		if facts.Hidden {
			continue
		}
		out = append(out, stageSummary{
			ID: facts.ID, Name: facts.Name, Status: facts.Status, PausedFrom: facts.PausedFrom,
			Verify: verifies[id].Phase, Quota: facts.Quota,
			PreCompletion: facts.PreCompletion, PreCompletionBlocked: facts.PreCompletionBlocked,
			Artifacts:  s.stageArtifacts(id, facts.Status, cfg.Artifacts),
			StagesFrom: facts.StagesFrom,
		})
	}
	return out
}

func (s *Service) costOf(bundle accounting.CostBundle) costSummary {
	cost := costSummary{Health: string(bundle.Health), HasData: bundle.HasData, Issues: len(bundle.Issues)}
	if s.cfg.ShowMoney {
		cost.CostUSD = (*float64)(nil)
	}
	if s.cfg.Cost == nil {
		cost.Health = string(accounting.HealthUnavailable)
		return cost
	}
	run := bundle.Run
	if run == nil || !bundle.HasData {
		return cost
	}
	cost.Coverage = run.Coverage
	// Usage that no invocation metered is unknown, not zero.
	if run.Metered > 0 {
		cost.Tokens = &tokenTotals{
			Total: run.TotalTokens, UncachedInput: run.UncachedInput, CacheRead: run.CacheRead,
			CacheWrite: run.CacheWriteTotal, Output: run.Output,
		}
	}
	if s.cfg.ShowMoney && run.PricedInvocations > 0 {
		usd := run.EstimatedCostUSD
		cost.CostUSD = &usd
	}
	return cost
}

// costNow is the cost section alone, for the cost resource and for noticing changes.
func (s *Service) costNow() costSummary {
	var bundle accounting.CostBundle
	if s.cfg.Cost != nil {
		bundle = s.cfg.Cost.CostSnapshot()
	}
	return s.costOf(bundle)
}

// escapeSegment percent-encodes everything but RFC 3986 unreserved characters: the SDK matches resource URIs
// against RFC 6570 templates, whose {var} does not accept a bare ':' or '/'.
func escapeSegment(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func statusURI(runID string) string { return "afm://runs/" + escapeSegment(runID) + "/status" }
func costURI(runID string) string   { return "afm://runs/" + escapeSegment(runID) + "/cost" }

func planURI(runID, stageID, revision string) string {
	return "afm://runs/" + escapeSegment(runID) + "/stages/" + escapeSegment(stageID) + "/plans/" + escapeSegment(revision)
}

func artifactURI(runID, artifactID string) string {
	return "afm://runs/" + escapeSegment(runID) + "/artifacts/" + artifactID
}

func revisionString(rev int64) string { return strconv.FormatInt(rev, 10) }

// runStatusInput is empty: the endpoint is bound to one run, so there is nothing to select.
type runStatusInput struct{}

func (s *Service) registerStatusTool() {
	addTool(s, toolRunStatus, func(ctx context.Context, _ *sdkmcp.CallToolRequest, _ runStatusInput) (*sdkmcp.CallToolResult, any, error) {
		release, err := s.enter()
		if err != nil {
			return errorResult(err), nil, nil
		}
		defer release()
		status, err := s.buildStatus(ctx)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return okResult(status), nil, nil
	})
}
