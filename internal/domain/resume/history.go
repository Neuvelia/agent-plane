package resume

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// class is the resume classification of one node (F3.3 FR3).
type class int

const (
	classPending class = iota
	classKept
	classUncertain
	classWaiting
	classSettled
)

// nodeHistory is what the log says about the latest node run of one node.
type nodeHistory struct {
	started   bool
	nodeRunID events.NodeRunID
	// requested says that this node run has asked for a decision; asked is true
	// between approval_requested and approval_decided.
	requested bool
	asked     bool
	// decision is the last recorded one of the node, of this node run or of one
	// that a retry replaced; "" when there is none.
	decision string
	// verdict is the recorded decision of this node run only.
	verdict string
	// decidedAt is when decision was recorded.
	decidedAt time.Time
	terminal  run.NodeState
	valueRef  map[string]string
	policy    policyFacts
}

// integration is one recorded workspace_integrated fact.
type integration struct {
	nodeID    string
	nodeRunID events.NodeRunID
	commit    string
	// unitCommit is the snapshot of the unit that was merged.
	unitCommit string
}

// history is the fold of a run's event log over all its process segments.
type history struct {
	nodes        map[string]*nodeHistory
	cancel       run.CancelReason
	integrations []integration
	baseSHA      string
	// sourceRoot is the source repository of the isolated nodes; empty while
	// none was prepared.
	sourceRoot string
	// isolated reports that the log holds a workspace_prepared, so the run may
	// have an integration ref.
	isolated     bool
	elapsed      time.Duration
	segmentStart time.Time
	segmentEnd   time.Time
}

func inconsistent(e events.Event, problem string) error {
	return fmt.Errorf("%w: event %d (%s): %s", ErrInconsistentLog, e.Sequence, e.Type, problem)
}

// readHistory folds a log that starts with run_started and has no run_finished.
func readHistory(log []events.Event, definition *graph.Definition) (*history, error) {
	h := &history{nodes: make(map[string]*nodeHistory, len(definition.Nodes))}
	for id := range definition.Nodes {
		h.nodes[id] = &nodeHistory{}
	}
	for i, e := range log {
		if e.GraphVersion != log[0].GraphVersion {
			return nil, inconsistent(e, "the graph version differs from run_started")
		}
		if (e.Type == events.RunStarted) != (i == 0) {
			return nil, inconsistent(e, "run_started must be the first event and only the first")
		}
		if err := h.observe(e); err != nil {
			return nil, err
		}
		if err := checkRequest(e, definition); err != nil {
			return nil, err
		}
		if err := h.checkVerdict(e, definition); err != nil {
			return nil, err
		}
	}
	h.closeSegment()
	return h, nil
}

func (h *history) observe(e events.Event) error {
	if e.Type == events.RunStarted || e.Type == events.RunResumed {
		h.closeSegment()
		h.segmentStart = e.Timestamp
	}
	h.segmentEnd = e.Timestamp
	if e.NodeID == "" {
		if p, ok := e.Payload.(events.CancelRequestedPayload); ok && p.Scope == events.CancelScopeRun && h.cancel == "" {
			h.cancel = run.CancelReason(p.Reason)
		}
		return nil
	}
	node, known := h.nodes[e.NodeID]
	if !known {
		return inconsistent(e, "the node is not in the graph")
	}
	h.observeWorkspace(e)
	node.policy.observe(e)
	return node.observe(e)
}

// checkRequest checks a request against the graph: only a human node asks, and
// only about its context inputs. The node is known to be in the graph.
func checkRequest(e events.Event, definition *graph.Definition) error {
	p, ok := e.Payload.(events.ApprovalRequestedPayload)
	if !ok {
		return nil
	}
	node := definition.Nodes[e.NodeID]
	if node.Type != nodeTypeHuman {
		return inconsistent(e, "the node is not a human node")
	}
	for _, item := range p.Context {
		if !listsInput(node.Config, item.Name) {
			return inconsistent(e, "the request shows an input that the node does not list")
		}
	}
	return nil
}

// checkVerdict requires the end of a human node to follow from the decision its
// node run recorded: it succeeds on an approval, or on a rejection under
// on_reject: continue (ADR-0043), and is rejected only by a rejection.
func (h *history) checkVerdict(e events.Event, definition *graph.Definition) error {
	p, ok := e.Payload.(events.NodeFinishedPayload)
	node := definition.Nodes[e.NodeID]
	if !ok || node.Type != nodeTypeHuman {
		return nil
	}
	verdict := h.nodes[e.NodeID].verdict
	mode, _ := node.Config["on_reject"].(string)
	succeeded := p.Status == string(run.NodeSucceeded)
	switch {
	case succeeded && verdict == events.ApprovalApproved,
		succeeded && verdict == events.ApprovalRejected && mode == graph.HumanRejectContinue,
		p.FailureKind == string(run.FailureRejected) && verdict == events.ApprovalRejected,
		!succeeded && p.FailureKind != string(run.FailureRejected):
		return nil
	}
	return inconsistent(e, "the node ended without the decision that this end needs")
}

// listsInput says whether name is one of config.context_inputs.
func listsInput(config graph.NodeConfig, name string) bool {
	switch names := config["context_inputs"].(type) {
	case []any:
		return slices.Contains(names, any(name))
	case []string:
		return slices.Contains(names, name)
	}
	return false
}

// decided holds the recorded decision of each node of ids that has one. Such a
// node has no recorded end, or it would not be among the uncertain ones.
func (h *history) decided(ids []string) map[string]string {
	decisions := map[string]string{}
	for _, id := range ids {
		if decision := h.nodes[id].decision; decision != "" {
			decisions[id] = decision
		}
	}
	return decisions
}

// closeSegment adds the current process segment to elapsed. A segment that
// ends before it started counts as zero, never as negative time. A clock that
// steps back within a segment still makes the sum too small, so the run may then
// get more than its limit: elapsed is a lower bound (F3.3 FR2).
func (h *history) closeSegment() {
	segment := max(h.segmentEnd.Sub(h.segmentStart), 0)
	h.elapsed += min(segment, math.MaxInt64-h.elapsed)
}

func (h *history) observeWorkspace(e events.Event) {
	switch p := e.Payload.(type) {
	case events.WorkspacePreparedPayload:
		h.isolated = true
		if h.baseSHA == "" {
			h.baseSHA, h.sourceRoot = p.BaseSHA, p.SourceRoot
		}
	case events.WorkspaceIntegratedPayload:
		h.integrations = append(h.integrations, integration{nodeID: e.NodeID, nodeRunID: e.NodeRunID, commit: p.IntegratedCommit, unitCommit: p.UnitCommit})
	}
}

func (n *nodeHistory) observe(e events.Event) error {
	switch p := e.Payload.(type) {
	case events.NodeStartedPayload:
		if n.terminal != "" {
			return inconsistent(e, "the node had already ended")
		}
		*n = nodeHistory{started: true, nodeRunID: e.NodeRunID, decision: n.decision, decidedAt: n.decidedAt}
	case events.AttemptStartedPayload:
		return n.enter(e)
	case events.ApprovalRequestedPayload:
		return n.request(e)
	case events.ApprovalDecidedPayload:
		return n.decide(e, p)
	case events.NodeFinishedPayload:
		return n.finish(e, p)
	case events.NodeTerminatedPayload:
		// A retried node can end under a new node run that never started.
		if p.Status == string(run.NodeSucceeded) {
			return inconsistent(e, "a node that never ran cannot succeed")
		}
		return n.end(e, run.NodeState(p.Status))
	}
	return nil
}

// request records the one question of a node run.
func (n *nodeHistory) request(e events.Event) error {
	if !n.started {
		return inconsistent(e, "the node had not started")
	}
	if n.requested {
		return inconsistent(e, "the node run had already asked for a decision")
	}
	n.requested, n.asked = true, true
	return n.enter(e)
}

// decide records the answer to the open request.
func (n *nodeHistory) decide(e events.Event, p events.ApprovalDecidedPayload) error {
	if !n.asked {
		return inconsistent(e, "there is no open request for a decision")
	}
	n.asked, n.decision, n.verdict, n.decidedAt = false, p.Decision, p.Decision, e.Timestamp
	return n.enter(e)
}

func (n *nodeHistory) finish(e events.Event, p events.NodeFinishedPayload) error {
	if !n.started {
		return inconsistent(e, "the node had not started")
	}
	if err := n.enter(e); err != nil {
		return err
	}
	n.valueRef = p.ValueRef
	return n.end(e, run.NodeState(p.Status))
}

// enter records activity inside a node run. Activity without node_started still
// makes the node started: its side effects may have happened.
func (n *nodeHistory) enter(e events.Event) error {
	if n.terminal != "" {
		return inconsistent(e, "the node had already ended")
	}
	if n.started && n.nodeRunID != e.NodeRunID {
		return inconsistent(e, "the node run is not the one that started")
	}
	n.started, n.nodeRunID = true, e.NodeRunID
	return nil
}

func (n *nodeHistory) end(e events.Event, state run.NodeState) error {
	if n.terminal != "" {
		return inconsistent(e, "the node had already ended")
	}
	switch state {
	case run.NodeSucceeded, run.NodeFailed, run.NodeSkipped, run.NodeCancelled:
		n.terminal = state
		return nil
	}
	return inconsistent(e, "the terminal status is unknown")
}

func (n *nodeHistory) class() class {
	switch {
	case n.terminal == run.NodeSucceeded:
		return classKept
	case n.terminal != "":
		return classSettled
	case !n.started:
		return classPending
	case n.asked: // only a human node can have asked
		return classWaiting
	}
	return classUncertain
}
