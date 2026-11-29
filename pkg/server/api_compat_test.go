package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/pkg/server"
)

// Engine pins this package's exported API; the assignments below fail to compile when it breaks.
func TestExportedStageAPICompiles(t *testing.T) {
	// Conversions pin the exact signatures.
	_ = (func(state.RunState, string, map[string]server.StageConfig, map[string]*accounting.CostView) []server.StageView)(server.BuildStageViews)
	_ = (func(*state.QuotaWait) *server.QuotaView)(server.NewQuotaView)
	_ = (func(context.Context, server.ApprovalActions, control.ApproveExpectedRequest) (control.ApprovalSnapshot, error))(server.ApprovalPreflight)

	quota := server.QuotaView{
		Provider: "claude", Window: "5h", Source: "structured",
		Until: time.Time{}, ResetAt: time.Time{}, PauseReason: "no_reset",
	}
	view := server.StageView{Quota: &quota, PreCompletion: &server.PreCompletionView{MaxFailures: 1}}
	verify := server.VerifyView{Step: 1, Kind: "ai", Name: "n", Command: "c", CommandName: "cn", Phase: server.VerifyPhaseRunning}
	phases := []string{
		server.VerifyPhaseRunning, server.VerifyPhasePass, server.VerifyPhaseNeedsChanges,
		server.VerifyPhaseInconclusive, server.VerifyPhaseAcceptedStalemate, server.VerifyPhaseError,
	}
	if view.Quota.Provider != "claude" || verify.Phase == "" || len(phases) != 6 {
		t.Fatal("unexpected values")
	}
}
