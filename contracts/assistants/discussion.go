package assistants

import (
	"errors"
	"fmt"
	"time"
)

// MessageAuthorKind is who a message speaks for, which may differ from the Executor that produced it.
type MessageAuthorKind string

const (
	AuthorHuman     MessageAuthorKind = "human"
	AuthorMainAgent MessageAuthorKind = "main_agent"
	AuthorAssistant MessageAuthorKind = "assistant"
	AuthorAFM       MessageAuthorKind = "afm"
)

// MessageAuthor: ID is the helper task or profile id for an assistant, a user id for a human, else empty.
type MessageAuthor struct {
	Kind MessageAuthorKind `json:"kind"`
	ID   string            `json:"id,omitempty"`
}

// Discussion rounds: one independent review and one bounded reply. Synthesis is separate, with its own limit.
// Freeform is an ordinary post outside the round budget.
const (
	RoundFreeform    = 0
	RoundIndependent = 1
	RoundDiscussion  = 2
	RoundSynthesis   = 3
)

// DiscussionMessage is one entry of a stage's discussion log.
type DiscussionMessage struct {
	ID string `json:"id"`
	// Executor is the command that actually ran; it may differ from Author.
	Author          MessageAuthor  `json:"author"`
	Role            string         `json:"role,omitempty"`
	Executor        string         `json:"executor,omitempty"`
	Round           int            `json:"round"`
	ParentMessageID string         `json:"parent_message_id,omitempty"`
	ContextVersion  ContextVersion `json:"context_version,omitempty"`
	// Stable finding or message ids; grouping uses these, never text similarity.
	Evidence []string `json:"evidence,omitempty"`
	Body     string   `json:"body,omitempty"`
	// set only for independent-round contributions
	Result *Result `json:"result,omitempty"`
	// participants also addressed, besides the stage agent
	Mentions []string `json:"mentions,omitempty"`
	// a human post asking the running agent to answer at once
	Interrupt bool `json:"interrupt,omitempty"`
	// a turn result afm posted as a reply
	AutoResult bool      `json:"auto_result,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	// Journal seq, the order shared with mesh messages; 0 in older state caches.
	Seq uint64 `json:"seq,omitempty"`
}

// ErrRoundLimitExceeded: the round is used or unknown.
var ErrRoundLimitExceeded = errors.New("assistants: discussion round limit exceeded")

// RoundUsage is always recomputed from messages, never stored.
type RoundUsage struct {
	IndependentUsed bool
	DiscussionUsed  bool
	SynthesisUsed   bool
}

// ComputeRoundUsage derives RoundUsage from messages.
func ComputeRoundUsage(messages []DiscussionMessage) RoundUsage {
	var u RoundUsage
	for _, m := range messages {
		switch m.Round {
		case RoundIndependent:
			u.IndependentUsed = true
		case RoundDiscussion:
			u.DiscussionUsed = true
		case RoundSynthesis:
			u.SynthesisUsed = true
		default:
		}
	}
	return u
}

// Allow reports whether the round is still open; synthesis has its own one-shot slot.
func (u RoundUsage) Allow(round int) error {
	switch round {
	case RoundFreeform:
		return nil // unconstrained: see RoundFreeform's doc comment
	case RoundIndependent:
		if u.IndependentUsed {
			return fmt.Errorf("%w: independent review round already used", ErrRoundLimitExceeded)
		}
	case RoundDiscussion:
		if u.DiscussionUsed {
			return fmt.Errorf("%w: discussion round already used", ErrRoundLimitExceeded)
		}
	case RoundSynthesis:
		if u.SynthesisUsed {
			return fmt.Errorf("%w: synthesis already invoked", ErrRoundLimitExceeded)
		}
	default:
		return fmt.Errorf("assistants: unknown discussion round %d", round)
	}
	return nil
}

// CollectRoundVerdicts maps author to verdict; a silent participant is absent, never counted as agreeing.
func CollectRoundVerdicts(messages []DiscussionMessage, round int) map[string]Verdict {
	out := map[string]Verdict{}
	for _, m := range messages {
		if m.Round != round || m.Result == nil {
			continue
		}
		out[m.Author.ID] = m.Result.Verdict
	}
	return out
}

// RestoreOrder orders by the id list, never by timestamps; unknown ids are skipped.
func RestoreOrder(ids []string, byID map[string]*DiscussionMessage) []DiscussionMessage {
	out := make([]DiscussionMessage, 0, len(ids))
	for _, id := range ids {
		if m, ok := byID[id]; ok && m != nil {
			out = append(out, *m)
		}
	}
	return out
}

// DisagreementOutcome: a numeric majority never decides who is right, any split needs synthesis.
type DisagreementOutcome struct {
	Agreed   bool
	Verdicts map[string]Verdict
}

// True for any disagreement, however lopsided.
func (o DisagreementOutcome) RequiresSynthesis() bool { return !o.Agreed }

// Disagree: zero or one responder counts as agreed.
func Disagree(verdicts map[string]Verdict) DisagreementOutcome {
	agreed := true
	first := VerdictInconclusive
	seen := false
	for _, v := range verdicts {
		if !seen {
			first = v
			seen = true
			continue
		}
		if v != first {
			agreed = false
		}
	}
	return DisagreementOutcome{Agreed: agreed, Verdicts: verdicts}
}

// FindingGroup is the messages referencing one finding id.
type FindingGroup struct {
	FindingID  string
	MessageIDs []string
}

// GroupByFindingID joins by Evidence id, not text, in first-seen order.
func GroupByFindingID(messages []DiscussionMessage) []FindingGroup {
	order := make([]string, 0)
	byID := map[string][]string{}
	for _, m := range messages {
		for _, ev := range m.Evidence {
			if _, ok := byID[ev]; !ok {
				order = append(order, ev)
			}
			byID[ev] = append(byID[ev], m.ID)
		}
	}
	groups := make([]FindingGroup, 0, len(order))
	for _, id := range order {
		groups = append(groups, FindingGroup{FindingID: id, MessageIDs: byID[id]})
	}
	return groups
}
