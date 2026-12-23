package stagepack

import (
	"fmt"
	"regexp"
)

// tokenLike matches the well-known shapes of access tokens: GitHub, GitLab, OpenAI and Anthropic, Slack, AWS, Google
// and Telegram bots. A token of another service passes unnoticed: this is a hint, not a guarantee.
var tokenLike = regexp.MustCompile(`\b(gh[pousr]_\w{30,}|github_pat_\w{30,}|glpat-[\w-]{20,}|sk-[\w-]{20,}|` +
	`xox[abprs]-[\w-]{10,}|AKIA[0-9A-Z]{16}|AIza[\w-]{35}|\d{8,10}:[\w-]{35})`)

// TokenWarnings names the stages whose with or fields next to use hold what looks like an access token, never the
// token itself: the run directory records both as written.
func TokenWarnings(r Resolved) []string {
	var warnings []string
	for _, s := range r.Stages {
		if tokenLike.MatchString(s.Site) {
			warnings = append(warnings, fmt.Sprintf("stage %q: a value in with or next to use looks like an access token; "+
				"afm stores it in the run directory as written. Pass the name of an environment variable instead", s.ID))
		}
	}
	return warnings
}
