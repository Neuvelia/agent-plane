package resume

import (
	"fmt"
	"math"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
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
	// asked is true between approval_requested and approval_decided.
	asked    bool
	terminal run.NodeState
	valueRef map[string]string
	policy   policyFacts
}

// integration is one recorded workspace_integrated fact.
type integration struct {
	nodeID    string
	nodeRunID events.NodeRunID
	commit    string
}

// history is the fold of a run's event log over all its process segments.
type history struct {
	nodes        map[string]*nodeHistory
	cancel       run.CancelReason
	integrations []integration
	baseSHA      string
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
			h.baseSHA = p.BaseSHA
		}
	case events.WorkspaceIntegratedPayload:
		h.integrations = append(h.integrations, integration{nodeID: e.NodeID, nodeRunID: e.NodeRunID, commit: p.IntegratedCommit})
	}
}

func (n *nodeHistory) observe(e events.Event) error {
	switch p := e.Payload.(type) {
	case events.NodeStartedPayload:
		if n.terminal != "" {
			return inconsistent(e, "the node had already ended")
		}
		*n = nodeHistory{started: true, nodeRunID: e.NodeRunID}
	case events.AttemptStartedPayload:
		return n.enter(e)
	case events.ApprovalRequestedPayload:
		n.asked = true
		return n.enter(e)
	case events.ApprovalDecidedPayload:
		n.asked = false
		return n.enter(e)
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

func (n *nodeHistory) class(nodeType string) class {
	switch {
	case n.terminal == run.NodeSucceeded:
		return classKept
	case n.terminal != "":
		return classSettled
	case !n.started:
		return classPending
	case n.asked && nodeType == nodeTypeHuman:
		return classWaiting
	}
	return classUncertain
}
