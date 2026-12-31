package stagepack

import (
	"fmt"
	"regexp"
)

// A hint, not a guarantee: tokens of other services pass unnoticed.
var tokenLike = regexp.MustCompile(`\b(gh[pousr]_\w{30,}|github_pat_\w{30,}|glpat-[\w-]{20,}|sk-[\w-]{20,}|` +
	`xox[abprs]-[\w-]{10,}|AKIA[0-9A-Z]{16}|AIza[\w-]{35}|\d{8,10}:[\w-]{35})`)

// TokenWarnings names the stages whose fields look like an access token, never the token itself:
// the run directory records them as written.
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
