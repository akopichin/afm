package assistants

import (
	"errors"
	"fmt"
	"strings"
)

// SynthesisInput is all the synthesizer may see: the discussion and the budget spent.
type SynthesisInput struct {
	Messages []DiscussionMessage
	Usage    RoundUsage
}

// SynthesisOutcome is the decoded candidate; exactly one of Proposal/NoGrounds is set.
type SynthesisOutcome struct {
	Proposal  *Proposal
	NoGrounds bool
	// required when NoGrounds
	Reason string
}

var (
	// Neither or both of Proposal/NoGrounds are set.
	ErrSynthesisAmbiguousOutcome = errors.New("assistants: synthesis must produce exactly one of a proposal or an explicit no-grounds record")
	// The proposal cites an id absent from the discussion.
	ErrSynthesisInventedEvidence = errors.New("assistants: synthesis references evidence that does not exist in the discussion")
	// Synthesis already ran for this discussion.
	ErrSynthesisBudgetExceeded = errors.New("assistants: synthesis exceeds its one-shot budget")
)

// ValidateSynthesis checks a candidate before acceptance: one-shot budget, one outcome, and real cited ids.
func ValidateSynthesis(input SynthesisInput, outcome SynthesisOutcome) error {
	if err := input.Usage.Allow(RoundSynthesis); err != nil {
		return fmt.Errorf("%w: %v", ErrSynthesisBudgetExceeded, err)
	}

	hasProposal := outcome.Proposal != nil
	if hasProposal == outcome.NoGrounds {
		return ErrSynthesisAmbiguousOutcome
	}
	if outcome.NoGrounds {
		if strings.TrimSpace(outcome.Reason) == "" {
			return errors.New("assistants: a no-grounds synthesis outcome requires an explicit reason")
		}
		return nil
	}

	knownMessages, knownFindings := knownReferenceIDs(input.Messages)
	for _, id := range outcome.Proposal.SourceMessageIDs {
		if !knownMessages[id] {
			return fmt.Errorf("%w: message %q", ErrSynthesisInventedEvidence, id)
		}
	}
	for _, id := range outcome.Proposal.SourceFindingIDs {
		if !knownFindings[id] {
			return fmt.Errorf("%w: finding %q", ErrSynthesisInventedEvidence, id)
		}
	}
	return nil
}

// includes finding ids from Evidence and from attached Results
func knownReferenceIDs(messages []DiscussionMessage) (messageIDs, findingIDs map[string]bool) {
	messageIDs = make(map[string]bool, len(messages))
	findingIDs = make(map[string]bool)
	for _, m := range messages {
		messageIDs[m.ID] = true
		for _, ev := range m.Evidence {
			findingIDs[ev] = true
		}
		if m.Result != nil {
			for _, f := range m.Result.Findings {
				findingIDs[f.ID] = true
			}
		}
	}
	return messageIDs, findingIDs
}
