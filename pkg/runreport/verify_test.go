package runreport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/akopichin/afm/pkg/usageview"
)

func writeRunFile(t *testing.T, runDir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(runDir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReportShowsAStageAcceptedWithoutTheReviewer(t *testing.T) {
	src := reportSources(t, func(runDir, _ string) {
		writeRunFile(t, runDir, "state.json", `{"flow_name":"my-flow"}`)
		writeRunFile(t, runDir, "notices.jsonl",
			`{"time":"2026-11-01T10:00:01Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","verdict":"needs_changes","reason":"wrong value"}}
{"time":"2026-11-01T10:00:02Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","verdict":"accepted_stalemate"}}
`)
	})
	r := mustBuild(t, src, Options{Mode: usageview.ModeTimeOnly})

	if r.Run.Flow != "my-flow" {
		t.Errorf("flow = %q, want the name from state.json", r.Run.Flow)
	}
	got := r.Stages[0].Verify
	if got == nil || got.Outcome != "accepted_stalemate" || got.Rounds != 1 || got.Rejected != 1 || got.Objection != "wrong value" {
		t.Errorf("build verify = %+v, want an accepted stalemate with its objection", got)
	}
	if r.Stages[1].Verify != nil {
		t.Errorf("test verify = %+v, want none for a stage without checks", r.Stages[1].Verify)
	}
	if r.Sources.Verify.State != SourceOK {
		t.Errorf("verify source = %+v, want ok", r.Sources.Verify)
	}
}

func TestReportVerifyOfAnUnfinishedStageIsNotAPass(t *testing.T) {
	src := reportSources(t, func(runDir, _ string) {
		writeRunFile(t, runDir, "notices.jsonl",
			`{"time":"2026-11-01T10:00:01Z","type":"verify_result","stage_id":"build","data":{"verification_id":"v1","step":1,"verdict":"pass"}}
`)
	})
	st := src.State.Stages["build"]
	st.Status = "running"
	src.State.Stages["build"] = st
	r := mustBuild(t, src, Options{Mode: usageview.ModeFull})
	if got := r.Stages[0].Verify.Outcome; got != VerifyUnfinished {
		t.Errorf("outcome = %q, want %q", got, VerifyUnfinished)
	}
}

func TestReportSaysWhenTheVerifyHistoryIsIncomplete(t *testing.T) {
	src := reportSources(t, func(runDir, _ string) {
		writeRunFile(t, runDir, "notices.jsonl", "{\"type\":\"verify_result\"\n")
	})
	r := mustBuild(t, src, Options{Mode: usageview.ModeFull})
	if r.Sources.Verify.State != SourceDegraded {
		t.Errorf("verify source = %+v, want degraded", r.Sources.Verify)
	}
	found := false
	for _, d := range r.Diagnostics {
		found = found || d.Code == "verify_degraded"
	}
	if !found {
		t.Errorf("diagnostics = %+v, want verify_degraded", r.Diagnostics)
	}
}
