package runreport

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
)

// A stage that is not done although its latest step passed or still runs.
const VerifyUnfinished = "unfinished"

// A stage without it has no recorded verification, which is not a passed one.
type VerifyReport struct {
	// pass, accepted_stalemate, needs_changes, inconclusive, error or unfinished.
	Outcome  string `json:"outcome"`
	Rounds   int    `json:"rounds"`
	Rejected int    `json:"rejected"`
	// What the reviewer still disagreed with; for needs_changes and accepted_stalemate.
	Objection  string `json:"objection,omitempty"`
	ReportPath string `json:"report_path,omitempty"`
}

type Verification struct {
	Stages map[string]stagestatus.VerifySummary
	Status SourceStatus
}

func loadVerification(runDir string) Verification {
	stages, err := stagestatus.SummarizeVerify(runDir)
	v := Verification{Stages: stages, Status: SourceStatus{State: SourceOK}}
	var pathErr *fs.PathError
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		v.Status = SourceStatus{State: SourceAbsent}
	case errors.As(err, &pathErr):
		v.Status = SourceStatus{State: SourceUnavailable, Reason: "io_failed"}
	default:
		v.Status = SourceStatus{State: SourceDegraded, Reason: "bad_lines"}
	}
	return v
}

func verifyReport(sum stagestatus.VerifySummary, status state.StageStatus) *VerifyReport {
	outcome := sum.Latest.Phase
	passing := outcome == stagestatus.VerifyPhasePass || outcome == stagestatus.VerifyPhaseRunning
	if passing && status != state.StatusDone {
		outcome = VerifyUnfinished
	}
	return &VerifyReport{
		Outcome: outcome, Rounds: sum.Rounds, Rejected: sum.Rejected,
		Objection: sum.Objection, ReportPath: sum.ReportPath,
	}
}

// The name is read from state.json: the replayed journal does not carry it.
func flowNameFromSnapshot(runDir string) string {
	data, err := os.ReadFile(filepath.Join(runDir, "state.json"))
	if err != nil {
		return ""
	}
	var snapshot struct {
		FlowName string `json:"flow_name"`
	}
	if json.Unmarshal(data, &snapshot) != nil {
		return ""
	}
	return snapshot.FlowName
}
