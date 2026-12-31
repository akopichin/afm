package agentcomm

import (
	"errors"
	"fmt"
	"strings"
)

// ErrAliasNotFound means no participant has the alias.
var ErrAliasNotFound = errors.New("agentcomm: unknown alias")

// AmbiguousAliasError lists all participants sharing an alias, so the sender can disambiguate.
type AmbiguousAliasError struct {
	Alias      string
	Candidates []ParticipantID
}

func (e *AmbiguousAliasError) Error() string {
	return fmt.Sprintf("agentcomm: alias %q matches %d participants", e.Alias, len(e.Candidates))
}

// ResolveAlias resolves a mention like "@qa", ignoring case, to the canonical ParticipantID, never the alias text.
// An empty alias never matches.
func ResolveAlias(alias string, roster []Participant) (ParticipantID, error) {
	needle := strings.ToLower(strings.TrimPrefix(alias, "@"))
	var candidates []ParticipantID
	for _, p := range roster {
		if p.Alias == "" {
			continue
		}
		if strings.ToLower(p.Alias) == needle {
			candidates = append(candidates, p.ID)
		}
	}
	switch len(candidates) {
	case 0:
		return "", fmt.Errorf("%w: %q", ErrAliasNotFound, alias)
	case 1:
		return candidates[0], nil
	default:
		return "", &AmbiguousAliasError{Alias: alias, Candidates: candidates}
	}
}

// CanAddress: every known kind may address any other; delegation depth limits spawning, not messaging.
// It rejects only unknown kinds; reachability and thread membership are checked elsewhere.
func CanAddress(from, to Participant) bool {
	return from.Kind.Valid() && to.Kind.Valid()
}
