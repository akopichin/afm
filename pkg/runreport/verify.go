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

// VerifyUnfinished is the outcome of a stage that is not done although its latest step passed or still runs.
const VerifyUnfinished = "unfinished"

// VerifyReport says how the checks of a stage ended. A stage without it has no recorded verification, which is not
// the same as a passed one.
type VerifyReport struct {
	// Outcome is pass, accepted_stalemate, needs_changes, inconclusive, error or unfinished.
	Outcome  string `json:"outcome"`
	Rounds   int    `json:"rounds"`
	Rejected int    `json:"rejected"`
	// Objection is what the reviewer still disagreed with; present for needs_changes and accepted_stalemate.
	Objection  string `json:"objection,omitempty"`
	ReportPath string `json:"report_path,omitempty"`
}

// Verification is the verify history of the run, read from its notices.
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

// flowNameFromSnapshot reads the flow's name from state.json: the journal, which the state is replayed from, does
// not carry it. Without a readable file the name stays empty.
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
