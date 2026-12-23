package stagepack

import (
	"strings"
	"testing"
)

func TestTokenWarningsNameTheStageAndNotTheToken(t *testing.T) {
	// Built from parts, so that no secret scanner takes the test for a leak.
	secret := strings.Repeat("a1B2", 10)
	tokens := []string{
		"ghp_" + secret, "github_pat_" + secret, "glpat-" + secret, "sk-ant-" + secret, "xoxb-" + secret,
		"AKIA" + strings.Repeat("A1", 8), "AIza" + secret[:35], "123456789:" + secret[:35],
	}
	for _, token := range tokens {
		r := Resolved{Stages: []StageRecord{{ID: "gate", Site: "use: ./packs/gate\nwith: {key: \"" + token + "\"}\n"}}}
		got := TokenWarnings(r)
		if len(got) != 1 || !strings.Contains(got[0], `stage "gate"`) || strings.Contains(got[0], token) {
			t.Errorf("%s…: warnings = %q, want one that names the stage without the token", token[:5], got)
		}
	}
}

func TestTokenWarningsPassOrdinaryValues(t *testing.T) {
	site := "id: task-review-of-the-long-module-name\nuse: {git: https://example.com/a.git, ref: 02bfe8fc24b440d80767710d4edd77738ca6614}\n" +
		"with: {token_env: SONAR_TOKEN, command: go test ./..., model: gpt-6-astra}\n"
	if got := TokenWarnings(Resolved{Stages: []StageRecord{{ID: "gate", Site: site}}}); got != nil {
		t.Errorf("warnings = %q, want none", got)
	}
}
