package main

import (
	"strings"
	"testing"

	"github.com/akopichin/afm/pkg/runreport"
)

func TestReportMarkdownNamesWhatTheReviewerNeverAccepted(t *testing.T) {
	var out strings.Builder
	m := reportMarkdown{w: &out, r: &runreport.Report{Stages: []runreport.StageReport{
		{ID: "build", Verify: &runreport.VerifyReport{Outcome: "accepted_stalemate", Rounds: 3, Rejected: 3, Objection: "filter\nis lost", ReportPath: "/r.md"}},
		{ID: "docs", Verify: &runreport.VerifyReport{Outcome: "pass", Rounds: 1}},
		{ID: "merge"},
	}}}
	m.verification()

	for _, want := range []string{
		"| build | **accepted without the reviewer's agreement** | 3 | 3 |",
		"| docs | pass | 1 | 0 |",
		"- build: filter is lost (report: `/r.md`)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "merge") {
		t.Errorf("a stage without checks is listed:\n%s", out.String())
	}
}
