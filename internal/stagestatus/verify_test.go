package stagestatus_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/internal/stagestatus"
)

func writeNotices(t *testing.T, runDir string, lines ...string) {
	t.Helper()
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "notices.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLatestVerifyWithoutFileHasNone(t *testing.T) {
	if got := stagestatus.LatestVerify(t.TempDir()); len(got) != 0 {
		t.Fatalf("LatestVerify = %v, want none", got)
	}
}

func TestLatestVerifyPicksLatestByTime(t *testing.T) {
	dir := t.TempDir()
	writeNotices(t, dir,
		`{"time":"2026-01-01T00:00:02Z","type":"verify_result","stage_id":"build","data":{"step":1,"kind":"ai","name":"review","command":"codex","verdict":"pass"}}`,
		`{"time":"2026-01-01T00:00:01Z","type":"verify_started","stage_id":"build","data":{"step":1}}`,
		`{"time":"2026-01-01T00:00:03Z","type":"assistant_activity","stage_id":"build","data":{"detail":"verify_started"}}`,
	)
	got := stagestatus.LatestVerify(dir)["build"]
	want := stagestatus.Verify{Step: 1, Kind: "ai", Name: "review", Command: "codex", Phase: stagestatus.VerifyPhasePass}
	if got != want {
		t.Fatalf("verify = %+v, want %+v", got, want)
	}
}

func TestLatestVerifyEqualTimeLaterLineWins(t *testing.T) {
	dir := t.TempDir()
	writeNotices(t, dir,
		`{"time":"2026-01-01T00:00:00Z","type":"verify_result","stage_id":"build","data":{"step":1,"verdict":"needs_changes"}}`,
		`{"time":"2026-01-01T00:00:00Z","type":"verify_started","stage_id":"build","data":{"step":2}}`,
	)
	got := stagestatus.LatestVerify(dir)["build"]
	if got.Phase != stagestatus.VerifyPhaseRunning || got.Step != 2 {
		t.Fatalf("verify = %+v, want step 2 running", got)
	}
}

func TestLatestVerifyLegacyNoticeHasNoName(t *testing.T) {
	dir := t.TempDir()
	writeNotices(t, dir,
		`{"time":"2026-01-01T00:00:00Z","type":"verify_started","stage_id":"build","data":{"step":1,"kind":"agent","command":"codex"}}`)
	got := stagestatus.LatestVerify(dir)["build"]
	if got.Name != "" || got.Kind != "agent" || got.Phase != stagestatus.VerifyPhaseRunning {
		t.Fatalf("verify = %+v, want kind agent, no name, running", got)
	}
}

func TestLatestVerifyPhases(t *testing.T) {
	for verdict, want := range map[string]string{
		"pass":               stagestatus.VerifyPhasePass,
		"needs_changes":      stagestatus.VerifyPhaseNeedsChanges,
		"inconclusive":       stagestatus.VerifyPhaseInconclusive,
		"accepted_stalemate": stagestatus.VerifyPhaseAcceptedStalemate,
		"surprise":           stagestatus.VerifyPhaseError,
		"":                   stagestatus.VerifyPhaseError,
	} {
		dir := t.TempDir()
		writeNotices(t, dir,
			`{"time":"2026-01-01T00:00:00Z","type":"verify_result","stage_id":"s","data":{"verdict":"`+verdict+`"}}`)
		if got := stagestatus.LatestVerify(dir)["s"].Phase; got != want {
			t.Errorf("verdict %q: phase %q, want %q", verdict, got, want)
		}
	}
}

func TestSummarizeVerifyCountsRoundsAndKeepsTheOpenObjection(t *testing.T) {
	dir := t.TempDir()
	writeNotices(t, dir,
		`{"time":"2026-01-01T00:00:01Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","step":1,"verdict":"pass"}}`,
		`{"time":"2026-01-01T00:00:02Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","step":2,"verdict":"needs_changes","reason":"first"}}`,
		`{"time":"2026-01-01T00:00:03Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v2","step":2,"verdict":"needs_changes","reason":"second","report_path":"/r"}}`,
		`{"time":"2026-01-01T00:00:04Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v2","step":2,"verdict":"accepted_stalemate","reason":"accepted"}}`,
		`{"time":"2026-01-01T00:00:05Z","type":"verify_result","stage_id":"docs","data":{"verification_id":"v3","step":1,"verdict":"needs_changes","reason":"old"}}`,
		`{"time":"2026-01-01T00:00:06Z","type":"verify_result","stage_id":"docs","data":{"verification_id":"v4","step":1,"verdict":"pass"}}`,
	)
	got, err := stagestatus.SummarizeVerify(dir)
	if err != nil {
		t.Fatal(err)
	}
	build := got["build"]
	if build.Rounds != 2 || build.Rejected != 2 || build.Latest.Phase != stagestatus.VerifyPhaseAcceptedStalemate ||
		build.Objection != "second" || build.ReportPath != "/r" {
		t.Errorf("build = %+v, want 2 rounds, 2 rejected, the second objection kept", build)
	}
	if docs := got["docs"]; docs.Rounds != 2 || docs.Rejected != 1 || docs.Objection != "" {
		t.Errorf("docs = %+v, want an objection cleared by the later pass", docs)
	}
}

func TestSummarizeVerifyReportsBadLinesAndAMissingFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := stagestatus.SummarizeVerify(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v, want ErrNotExist", err)
	}
	writeNotices(t, dir,
		`{"type":"verify_result","stage_id":`,
		`{"time":"2026-01-01T00:00:01Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","verdict":"pass"}}`)
	got, err := stagestatus.SummarizeVerify(dir)
	if err == nil || got["build"].Rounds != 1 {
		t.Errorf("got %+v err %v, want the readable round and an error", got, err)
	}
}
