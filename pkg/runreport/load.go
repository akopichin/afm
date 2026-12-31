// Package runreport builds a run's offline report, the dashboard's read model, without opening a store for writing.
package runreport

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/akopichin/afm-engine/engine"
	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/agentjobs"
	"github.com/akopichin/afm/contracts/budget"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
)

type SourceState string

const (
	SourceOK          SourceState = "ok"
	SourceAbsent      SourceState = "absent"
	SourceDegraded    SourceState = "degraded"
	SourceUnavailable SourceState = "unavailable"
	SourceCorrupt     SourceState = "corrupt"
)

type SourceStatus struct {
	State  SourceState `json:"state"`
	Reason string      `json:"reason,omitempty"`
}

// Injects the clock so the report is reproducible.
type LoadOptions struct {
	Now func() time.Time
	// Masks titles of a run kept outside <root>/.afm/runs; inside it the run's own project is used.
	AfmRoot string
	// Test seam between the two reads of one snapshot.
	afterStateRead func()
}

type Ledger struct {
	Records []accounting.UsageRecord
	Status  SourceStatus
	// nil for ok and absent.
	Err error
}

type Journal struct {
	Snapshot agentjobs.Snapshot
	Status   SourceStatus
}

// The side agent's own ledger and journal, outside the run total.
type Assistant struct {
	Dir     string
	Usage   Ledger
	Journal Journal
}

type Sources struct {
	RunDir string
	RunID  string
	AsOf   time.Time
	State  state.RunState
	// Zero when MetaErr is set.
	Meta      accounting.AnalyticsMeta
	MetaErr   error
	Usage     Ledger
	Jobs      Journal
	Assistant Assistant
	Verify    Verification
	// Left out unless asked for by name.
	HiddenPoints map[string]bool
	// nil when BudgetsErr is set.
	Budgets    []budget.View
	BudgetsErr error
}

// Bounds re-reads of a run that writes while being read.
const snapshotReads = 3

// Only an unreplayable state is an error; other sources degrade, so a partial report survives a broken file.
func Load(runDir string, opts LoadOptions) (*Sources, error) {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	asOf := now().UTC().Truncate(time.Millisecond)

	// "." has no usable base name and no sibling side-agent dir.
	if abs, err := filepath.Abs(runDir); err == nil {
		runDir = abs
	}
	rs, meta, metaErr, err := readStateAndMeta(runDir, opts)
	if err != nil {
		return nil, err
	}
	if rs.FlowName == "" {
		rs.FlowName = flowNameFromSnapshot(runDir)
	}
	src := &Sources{
		RunDir:       runDir,
		RunID:        filepath.Base(runDir),
		AsOf:         asOf,
		State:        rs,
		Meta:         meta,
		MetaErr:      metaErr,
		HiddenPoints: stagestatus.HiddenPoints(runDir, rs),
		Usage:        loadLedger(runDir),
		Jobs:         loadJournal(runDir),
		Verify:       loadVerification(runDir),
	}
	absent := SourceStatus{State: SourceAbsent}
	src.Assistant = Assistant{Usage: Ledger{Status: absent}, Journal: Journal{Status: absent}}
	if sideDir := sideAgentDir(runDir); sideDir != "" {
		src.Assistant = Assistant{Dir: sideDir, Usage: loadLedger(sideDir), Journal: loadJournal(sideDir)}
	}
	src.Budgets, src.BudgetsErr = engine.BudgetViewsOffline(runDir)
	return src, nil
}

// The state is kept, but analytics lists no stages or agents the state may not have.
var errJournalChanging = errors.New("the run journal changed during every read, so its stages and agents are not from the same moment as the state")

// Repeats when a running run appended between the two replays, so stage lists come from one journal.
func readStateAndMeta(runDir string, opts LoadOptions) (rs state.RunState, meta accounting.AnalyticsMeta, metaErr, err error) {
	read := analyticsMetaReader(runDir, opts.AfmRoot)
	for range snapshotReads {
		size := journalSize(runDir)
		rs, err = implstate.LoadRunState(runDir)
		if err != nil {
			return rs, meta, nil, fmt.Errorf("load state: %w", err)
		}
		if opts.afterStateRead != nil {
			opts.afterStateRead()
		}
		meta, metaErr = read()
		if journalSize(runDir) == size {
			return rs, meta, metaErr, nil
		}
	}
	return rs, accounting.AnalyticsMeta{}, errJournalChanging, nil
}

func journalSize(runDir string) int64 {
	info, err := os.Stat(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		return -1
	}
	return info.Size()
}

// <afm>/runs/<id> → <afm>/side-agent/<id>; unknown elsewhere.
func sideAgentDir(runDir string) string {
	runs := filepath.Dir(runDir)
	if filepath.Base(runs) != runsDirName {
		return ""
	}
	dir := filepath.Join(filepath.Dir(runs), "side-agent", filepath.Base(runDir))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

func loadLedger(dir string) Ledger {
	if _, err := os.Stat(filepath.Join(dir, "usage.jsonl")); errors.Is(err, fs.ErrNotExist) {
		return Ledger{Status: SourceStatus{State: SourceAbsent}}
	}
	led, err := accounting.Load(dir)
	switch {
	case err == nil:
		return Ledger{Records: led.Records(), Status: SourceStatus{State: SourceOK}}
	case errors.Is(err, accounting.ErrCorruptUsage):
		return Ledger{Status: SourceStatus{State: SourceCorrupt, Reason: "corrupt_usage"}, Err: err}
	default:
		return Ledger{Status: SourceStatus{State: SourceUnavailable, Reason: "io_failed"}, Err: err}
	}
}

func loadJournal(dir string) Journal {
	snap, err := agentjobs.Load(dir)
	if err != nil {
		// The facts builder reads Health, not Status.
		snap.Health = agentjobs.Health{Status: agentjobs.HealthUnavailable, Reasons: []string{agentjobs.ReasonIOFailed}}
		return Journal{Snapshot: snap, Status: SourceStatus{State: SourceUnavailable, Reason: agentjobs.ReasonIOFailed}}
	}
	status := SourceStatus{State: SourceOK}
	switch snap.Health.Status {
	case agentjobs.HealthDegraded:
		status.State = SourceDegraded
	case agentjobs.HealthUnavailable:
		status.State = SourceUnavailable
	default:
	}
	if len(snap.Health.Reasons) > 0 {
		status.Reason = snap.Health.Reasons[0]
	}
	if status.State == SourceUnavailable && status.Reason == agentjobs.ReasonNoJournal {
		status.State = SourceAbsent
	}
	return Journal{Snapshot: snap, Status: status}
}
