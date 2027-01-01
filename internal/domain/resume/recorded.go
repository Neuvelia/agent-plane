package resume

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Recorded is what the log says about a run that a resume continues: the part of
// a live run's memory that executing a Plan needs back.
type Recorded struct {
	// Cancel is the reason of the first run-scoped cancel_requested; empty when
	// the log holds none.
	Cancel run.CancelReason
	// Nodes holds every node of the graph.
	Nodes map[string]RecordedNode
	// Isolation is zero for a run without isolated units.
	Isolation Isolation
}

// RecordedNode is the latest node run of one node as the log left it.
type RecordedNode struct {
	// NodeRunID is that of the terminal event, else of the start; empty for a
	// node with neither.
	NodeRunID events.NodeRunID
	// State is the terminal state, empty when the node has not ended.
	State run.NodeState
	// FailureKind, Reason and DiagnosticCodes are those of the terminal event.
	FailureKind     run.FailureKind
	Reason          run.CancelReason
	DiagnosticCodes []string
	// RanFor is the time from node_started to the node's last event, a lower
	// bound like Plan.Elapsed; zero for a node that did not start.
	RanFor time.Duration
	// OpenAttempt has attempt_started and no attempt_finished; OpenCheckID names
	// the Check Result it already recorded, if any.
	OpenAttempt events.AttemptID
	OpenCheckID string
	// AcceptedAttempt is the attempt of a green Return Envelope.
	AcceptedAttempt events.AttemptID
	// Request is the node run's approval_requested; nil for a node that did not
	// ask. A waiting human node is decided on exactly this, not on a new one.
	Request *events.ApprovalRequestedPayload
	// WorkspacePath is the worktree the node run recorded as prepared; empty for
	// a node that is not isolated or was cut before the record. It is untrusted.
	WorkspacePath string

	startedAt time.Time
}

// Check verifies that plan was built from log, definition and the run limit
// (nil for none) and returns what executing it needs from the log. A plan that
// is stale, edited or made for another run is an error: executing it could run
// accepted or uncertain work again, or past its limit. So is one that runs a
// node again that the execution policy had blocked. The flag choices and the
// value and workspace facts of Build are not repeated.
func Check(log []events.Event, definition *graph.Definition, plan Plan, limit *time.Duration) (Recorded, error) {
	if len(log) == 0 || definition == nil {
		return Recorded{}, fmt.Errorf("%w: no events", ErrInconsistentLog)
	}
	for _, e := range log {
		if e.RunID != log[0].RunID || e.Type == events.RunFinished {
			return Recorded{}, inconsistent(e, "the event is of another run or ends the run")
		}
	}
	h, err := readHistory(log, definition)
	if err != nil {
		return Recorded{}, err
	}
	classes := make(map[string]class, len(h.nodes))
	for id, node := range h.nodes {
		classes[id] = node.class()
	}
	want, err := wantedPlan(h, classes, definition, limit)
	if err != nil {
		return Recorded{}, err
	}
	if err := matchPlan(plan, want); err != nil {
		return Recorded{}, fmt.Errorf("the plan does not belong to the log: %w", err)
	}
	if err := checkPolicyBlocks(h, plan.Retried); err != nil {
		return Recorded{}, err
	}
	recorded := record(log, h)
	recorded.Isolation = h.isolation(classes)
	return recorded, nil
}

// wantedPlan is what the log, the graph and the run limit give on their own.
func wantedPlan(h *history, classes map[string]class, definition *graph.Definition, limit *time.Duration) (Plan, error) {
	bindings, compiled := graph.CompileBindings(definition)
	if !compiled.Valid() {
		return Plan{}, errors.New("the graph definition is not valid")
	}
	want := newPlan(h, classes)
	want.applyRunLimit(limit)
	return want, want.applyUnrecordedOutputs(h, bindings)
}

// matchPlan compares the classification, the times and the finish of plan with
// want, what the log and the run limit give.
func matchPlan(plan, want Plan) error {
	if !sameClasses(plan, want) {
		return errors.New("the node classes differ")
	}
	if plan.Elapsed != want.Elapsed || !sameDuration(plan.Remaining, want.Remaining) {
		return errors.New("the elapsed or remaining run time differs")
	}
	if !sameFinish(plan.Finish, want.Finish) {
		return errors.New("the way the run finishes differs")
	}
	retried := want.Uncertain
	if plan.Finish.Ends() {
		retried = nil
	}
	if !slices.Equal(plan.Retried, retried) {
		return errors.New("the retried nodes differ")
	}
	return nil
}

func sameClasses(a, b Plan) bool {
	return slices.Equal(a.Kept, b.Kept) && slices.Equal(a.Pending, b.Pending) &&
		slices.Equal(a.Uncertain, b.Uncertain) && slices.Equal(a.Waiting, b.Waiting) &&
		slices.Equal(a.Settled, b.Settled)
}

func sameDuration(a, b *time.Duration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// sameFinish compares the ways two plans end the run.
func sameFinish(a, b Finish) bool {
	return a.State() == b.State() && a.CancelReason() == b.CancelReason() &&
		slices.Equal(a.UnrecordedOutputs(), b.UnrecordedOutputs())
}

func record(log []events.Event, h *history) Recorded {
	recorded := Recorded{Cancel: h.cancel, Nodes: make(map[string]RecordedNode, len(h.nodes))}
	for id, node := range h.nodes {
		recorded.Nodes[id] = RecordedNode{NodeRunID: node.nodeRunID, State: node.terminal}
	}
	for _, e := range log {
		if node, ok := recorded.Nodes[e.NodeID]; ok {
			node.observe(e, h.nodes[e.NodeID].nodeRunID)
			recorded.Nodes[e.NodeID] = node
		}
	}
	return recorded
}

// observe folds one event of the node. current is the node run that started
// last; events of earlier node runs, abandoned by a --retry, do not count.
func (n *RecordedNode) observe(e events.Event, current events.NodeRunID) {
	if p, ok := e.Payload.(events.NodeTerminatedPayload); ok {
		n.end(e, p.FailureKind, p.Reason, p.DiagnosticCodes)
		return
	}
	if e.NodeRunID != current {
		return
	}
	switch p := e.Payload.(type) {
	case events.NodeStartedPayload:
		n.startedAt = e.Timestamp
	case events.NodeFinishedPayload:
		n.end(e, p.FailureKind, p.Reason, p.DiagnosticCodes)
	default:
		n.observeAttempt(e)
	}
	if !n.startedAt.IsZero() {
		n.RanFor = max(e.Timestamp.Sub(n.startedAt), 0)
	}
}

func (n *RecordedNode) observeAttempt(e events.Event) {
	switch p := e.Payload.(type) {
	case events.AttemptStartedPayload:
		n.OpenAttempt, n.OpenCheckID = e.AttemptID, ""
	case events.GateCheckPayload:
		if e.AttemptID != "" && e.AttemptID == n.OpenAttempt {
			n.OpenCheckID = p.CheckID
		}
	case events.ReturnEnvelopePayload:
		if p.Verdict == events.CheckGreen {
			n.AcceptedAttempt = p.AttemptID
		}
	case events.AttemptFinishedPayload:
		n.OpenAttempt, n.OpenCheckID = "", ""
	case events.ApprovalRequestedPayload:
		p.Context = slices.Clone(p.Context)
		p.BlastRadius = p.BlastRadius.Clone()
		n.Request = &p
	case events.WorkspacePreparedPayload:
		n.WorkspacePath = p.Path
	}
}

func (n *RecordedNode) end(e events.Event, kind, reason string, codes []string) {
	n.NodeRunID, n.FailureKind, n.Reason = e.NodeRunID, run.FailureKind(kind), run.CancelReason(reason)
	n.DiagnosticCodes = slices.Clone(codes)
}
