package stagestatus

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	bus "github.com/akopichin/afm/contracts/events"
)

const (
	VerifyPhaseRunning = "running"
	VerifyPhasePass    = "pass"
	// Synthesized when review_patience fires: not a clean pass, but the stage is accepted.
	VerifyPhaseAcceptedStalemate = "accepted_stalemate"
	VerifyPhaseNeedsChanges      = "needs_changes"
	VerifyPhaseInconclusive      = "inconclusive"
	VerifyPhaseError             = "error"
)

type Verify struct {
	Step    int
	Kind    string
	Name    string
	Command string
	Phase   string
}

type verifyNotice struct {
	Time    time.Time      `json:"time"`
	Type    string         `json:"type"`
	StageID string         `json:"stage_id"`
	Data    map[string]any `json:"data"`
}

// Starts both verify notice types as a quoted JSON string.
var verifyTypePrefix = []byte(`"verify_`)

// LatestVerify keeps one step per stage: the latest by time, the later line on a tie.
func LatestVerify(runDir string) map[string]Verify {
	best := make(map[string]verifyNotice)
	// A partial read still shows what it found: a live view polls again.
	_ = scanVerify(runDir, func(n verifyNotice) {
		if cur, ok := best[n.StageID]; !ok || !n.Time.Before(cur.Time) {
			best[n.StageID] = n
		}
	})
	verifies := make(map[string]Verify, len(best))
	for stageID, notice := range best {
		verifies[stageID] = verifyFromNotice(notice)
	}
	return verifies
}

type VerifySummary struct {
	Latest   Verify
	Rounds   int
	Rejected int
	// Of the latest rejection; emptied once a later round passes.
	Objection  string
	ReportPath string
}

// SummarizeVerify returns what could be read together with the error.
func SummarizeVerify(runDir string) (map[string]VerifySummary, error) {
	type history struct {
		latest   verifyNotice
		rounds   map[string]bool
		rejected map[string]bool
		last     verifyNotice
	}
	stages := make(map[string]*history)
	err := scanVerify(runDir, func(n verifyNotice) {
		h := stages[n.StageID]
		if h == nil {
			h = &history{rounds: map[string]bool{}, rejected: map[string]bool{}}
			stages[n.StageID] = h
		}
		id := stringField(n.Data, "verification_id")
		h.rounds[id] = true
		if !n.Time.Before(h.latest.Time) {
			h.latest = n
		}
		if stringField(n.Data, "verdict") == VerifyPhaseNeedsChanges {
			h.rejected[id] = true
			h.last = n
		}
	})
	out := make(map[string]VerifySummary, len(stages))
	for stageID, h := range stages {
		sum := VerifySummary{Latest: verifyFromNotice(h.latest), Rounds: len(h.rounds), Rejected: len(h.rejected)}
		if sum.Latest.Phase == VerifyPhaseNeedsChanges || sum.Latest.Phase == VerifyPhaseAcceptedStalemate {
			sum.Objection = stringField(h.last.Data, "reason")
			sum.ReportPath = stringField(h.last.Data, "report_path")
		}
		out[stageID] = sum
	}
	return out, err
}

func scanVerify(runDir string, visit func(verifyNotice)) error {
	f, err := os.Open(filepath.Join(runDir, "notices.jsonl"))
	if err != nil {
		return err
	}
	defer f.Close()

	var bad error
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		// Activity notices are high volume and polled often: decode only possible verify lines.
		if !bytes.Contains(sc.Bytes(), verifyTypePrefix) {
			continue
		}
		var n verifyNotice
		if err := json.Unmarshal(sc.Bytes(), &n); err != nil {
			bad = errors.Join(bad, err)
			continue
		}
		if n.Type == string(bus.EventVerifyStarted) || n.Type == string(bus.EventVerifyResult) {
			visit(n)
		}
	}
	return errors.Join(bad, sc.Err())
}

func verifyFromNotice(n verifyNotice) Verify {
	v := Verify{
		Step:    intField(n.Data, "step"),
		Kind:    stringField(n.Data, "kind"),
		Name:    stringField(n.Data, "name"),
		Command: stringField(n.Data, "command"),
	}
	if n.Type == string(bus.EventVerifyStarted) {
		v.Phase = VerifyPhaseRunning
		return v
	}
	switch verdict := stringField(n.Data, "verdict"); verdict {
	case VerifyPhasePass, VerifyPhaseNeedsChanges, VerifyPhaseInconclusive, VerifyPhaseAcceptedStalemate:
		v.Phase = verdict
	default:
		v.Phase = VerifyPhaseError
	}
	return v
}

func intField(data map[string]any, key string) int {
	if n, ok := data[key].(float64); ok {
		return int(n)
	}
	return 0
}

func stringField(data map[string]any, key string) string {
	if s, ok := data[key].(string); ok {
		return s
	}
	return ""
}
