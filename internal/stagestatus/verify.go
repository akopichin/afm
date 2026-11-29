package stagestatus

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	bus "github.com/akopichin/afm/contracts/events"
)

// Verify.Phase values.
const (
	VerifyPhaseRunning = "running"
	VerifyPhasePass    = "pass"
	// VerifyPhaseAcceptedStalemate is the accepted outcome afm synthesizes when review_patience fires: not a clean
	// pass, but not an error either, because the stage is accepted.
	VerifyPhaseAcceptedStalemate = "accepted_stalemate"
	VerifyPhaseNeedsChanges      = "needs_changes"
	VerifyPhaseInconclusive      = "inconclusive"
	VerifyPhaseError             = "error"
)

// Verify is the latest verify step of a stage: running after verify_started, a verdict or error after verify_result.
type Verify struct {
	Step    int
	Kind    string
	Name    string
	Command string
	Phase   string
}

// verifyNotice is one notices.jsonl line, decoded just enough to pick out the verify entries.
type verifyNotice struct {
	Time    time.Time      `json:"time"`
	Type    string         `json:"type"`
	StageID string         `json:"stage_id"`
	Data    map[string]any `json:"data"`
}

// verifyTypePrefix starts both verify notice types as a quoted JSON string value.
var verifyTypePrefix = []byte(`"verify_`)

// LatestVerify scans notices.jsonl once and keeps one verify step per stage: the latest by time, the later line on a
// tie. Without the file no stage has a verify.
func LatestVerify(runDir string) map[string]Verify {
	f, err := os.Open(filepath.Join(runDir, "notices.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()

	best := make(map[string]verifyNotice)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		// Activity notices are high volume and polled every few seconds: decode only lines that can be verify ones.
		if !bytes.Contains(sc.Bytes(), verifyTypePrefix) {
			continue
		}
		var n verifyNotice
		if json.Unmarshal(sc.Bytes(), &n) != nil {
			continue
		}
		if n.Type != string(bus.EventVerifyStarted) && n.Type != string(bus.EventVerifyResult) {
			continue
		}
		if cur, ok := best[n.StageID]; !ok || !n.Time.Before(cur.Time) {
			best[n.StageID] = n
		}
	}

	verifies := make(map[string]Verify, len(best))
	for stageID, notice := range best {
		verifies[stageID] = verifyFromNotice(notice)
	}
	return verifies
}

// verifyFromNotice maps verify_started to running and verify_result to its verdict, or error for an unknown one.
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

// intField and stringField read JSON fields without panicking; numbers decode as float64.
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
