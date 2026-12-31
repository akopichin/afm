package assistants

import (
	"encoding/json"
	"fmt"
	"time"
)

// ProposalType is the kind of change a Proposal asks to commit.
type ProposalType string

const (
	// ProposalFeedback delivers text to the stage's agent via Revise.
	ProposalFeedback ProposalType = "feedback"
	// ProposalAttachAssistant attaches a new helper task.
	ProposalAttachAssistant ProposalType = "attach_assistant"
	// ProposalAddStage inserts a new stage into the flow.
	ProposalAddStage ProposalType = "add_stage"
	// ProposalRequiredChange flips a task between advisory and required.
	ProposalRequiredChange ProposalType = "required_change"
)

// ProposalStatus: pending to dismissed, stale or accepted; accepted to queued, then delivered or delivery_failed.
type ProposalStatus string

const (
	ProposalPending        ProposalStatus = "pending"
	ProposalDismissed      ProposalStatus = "dismissed"
	ProposalStale          ProposalStatus = "stale"
	ProposalAccepted       ProposalStatus = "accepted"
	ProposalQueued         ProposalStatus = "queued"
	ProposalDelivered      ProposalStatus = "delivered"
	ProposalDeliveryFailed ProposalStatus = "delivery_failed"
)

// Terminal reports whether nothing further can happen.
func (s ProposalStatus) Terminal() bool {
	switch s {
	case ProposalDismissed, ProposalStale, ProposalDelivered, ProposalDeliveryFailed:
		return true
	default:
		return false
	}
}

// Closed set: no "fixed" status; delivered only from queued, so an HTTP 200 accept lands on accepted.
var proposalTransitions = map[ProposalStatus][]ProposalStatus{
	ProposalPending:  {ProposalDismissed, ProposalStale, ProposalAccepted},
	ProposalAccepted: {ProposalQueued, ProposalDeliveryFailed},
	ProposalQueued:   {ProposalDelivered, ProposalDeliveryFailed},
}

// ProposalDecision is one entry of the decision history.
type ProposalDecision struct {
	Status ProposalStatus `json:"status"`
	Reason string         `json:"reason,omitempty"`
	Actor  string         `json:"actor,omitempty"`
	At     time.Time      `json:"at"`
}

// Proposal is a human-confirmable change request synthesized from a discussion.
type Proposal struct {
	ID string `json:"id"`
	// TaskID is empty for a stage-level proposal.
	StageID string       `json:"stage_id"`
	TaskID  string       `json:"task_id,omitempty"`
	Type    ProposalType `json:"type"`
	Title   string       `json:"title"`
	// Payload is the machine-actionable change, so delivery never parses Rationale prose.
	Rationale string          `json:"rationale,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	// Provenance; synthesis.go checks the ids resolve before a proposal is valid.
	Authors          []MessageAuthor `json:"authors,omitempty"`
	SourceMessageIDs []string        `json:"source_message_ids,omitempty"`
	SourceFindingIDs []string        `json:"source_finding_ids,omitempty"`
	// Thread of SourceMessageIDs, computed from StageID whether or not it was opened yet.
	ThreadID string `json:"thread_id,omitempty"`
	// A moved stage generation makes the proposal stale; ExpectedGraphRevision is reserved and never checked.
	ExpectedStageGeneration uint64 `json:"expected_stage_generation"`
	ExpectedGraphRevision   string `json:"expected_graph_revision,omitempty"`

	Status  ProposalStatus     `json:"status"`
	History []ProposalDecision `json:"history,omitempty"`
	// idempotency anchor for accept
	OperationID string    `json:"operation_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// CanTransition reports whether `to` is legal from the current status.
func (p Proposal) CanTransition(to ProposalStatus) bool {
	for _, allowed := range proposalTransitions[p.Status] {
		if allowed == to {
			return true
		}
	}
	return false
}

// CheckGeneration errors if the stage moved to another attempt since synthesis.
func (p Proposal) CheckGeneration(currentGeneration uint64) error {
	if p.ExpectedStageGeneration != currentGeneration {
		return fmt.Errorf("assistants: proposal %s is stale: expected stage generation %d, current is %d",
			p.ID, p.ExpectedStageGeneration, currentGeneration)
	}
	return nil
}
