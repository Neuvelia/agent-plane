package runexport

import (
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Input is everything Build needs. The composition root maps a stored run to
// it; this package never sees the store.
type Input struct {
	// Events are the readable events of one run in log order.
	Events []events.Event
	// NodeTypes maps node id to the node type from the graph snapshot. A node
	// missing from the map has an empty type.
	NodeTypes map[string]string
	// Status is the run status as the store reports it, used only when the log
	// has no run_finished event (normally "interrupted").
	Status string
	// Truncated reports that the log ended with a torn line.
	Truncated bool
}

// Run is the export model of one run.
type Run struct {
	RunID          string
	GraphID        string
	GraphVersion   string
	Status         string
	StartedAt      *time.Time
	FinishedAt     *time.Time
	DurationMS     *int64
	RuntimeVersion string
	Repo           Repo
	EventSchema    SchemaRange
	Truncated      bool
	// Nodes are ordered by the sequence of each node's first event.
	Nodes []Node
	// Reason is the terminal cause recorded in run_finished.reason (F3.4,
	// ADR-0028), for example run_timeout. It is empty when the run recorded
	// none (an older schema, a success or no run_finished) or when the value
	// is outside the closed cause vocabulary.
	Reason string
}

// Repo is the repository provenance of a run; empty members were not recorded.
type Repo struct {
	Name   string
	ID     string
	Branch string
	Commit string
}

// SchemaRange is the lowest and highest event schema seen in the log.
type SchemaRange struct {
	Min int
	Max int
}

// Node is one graph node that has at least one event.
type Node struct {
	NodeID string
	// NodeType is empty when the graph snapshot does not name the node.
	NodeType        string
	Status          string
	FailureKind     string
	DiagnosticCodes []string
	DurationMS      *int64
	// Attempts are ordered by node run, then by attempt number; never empty.
	Attempts []Attempt
}

// Attempt is one produce/check cycle, or the synthetic attempt 1 of a node run
// without attempt events.
type Attempt struct {
	Number int
	Status string
	// CheckID is the check named by attempt_finished.check_id; empty when none.
	CheckID    string
	DurationMS *int64
	Checks     []Check
	// HumanDecision is "approved" or "rejected", empty when none.
	HumanDecision string
	// Usage is nil when nothing about usage is known.
	Usage *Usage
	// abandoned marks an attempt of a node run that a resume replaced; the
	// node's failure_kind is not its reason.
	abandoned bool
}

// Check is one gate_check result.
type Check struct {
	CheckID    string
	Kind       string
	Verdict    string
	Reason     string
	DurationMS *int64
}

// Usage holds the validated usage members. A nil member is unknown, which is
// different from a provider-reported zero.
type Usage struct {
	InputTokens  *int64
	OutputTokens *int64
	ProviderCost *string
	Currency     *string
	ModelName    *string
}
