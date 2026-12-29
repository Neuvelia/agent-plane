package run

import "github.com/Neuvelia/tarmind/internal/domain/events"

// ApprovalRequest is what a DecisionProvider shows to a person. Prompt and
// Context are already redacted and bounded. BlastRadius is the level the
// engine computed for the request (F3.9d, ADR-0078), the same value recorded
// on approval_requested; it is advisory and never decides.
type ApprovalRequest struct {
	RunID       events.RunID
	NodeID      string
	NodeRunID   events.NodeRunID
	Prompt      string
	Context     []events.ApprovalContext
	BlastRadius *events.BlastRadius
}

// Decision is a human's answer. Comment is bounded by the event contract.
type Decision struct {
	Approve bool
	Comment string
}
