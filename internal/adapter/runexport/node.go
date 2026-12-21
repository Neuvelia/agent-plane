package runexport

import (
	"sort"
	"time"

	"agentplane/internal/domain/events"
)

// nodeAccumulator accumulates the events of one node.
type nodeAccumulator struct {
	node      Node
	firstSeq  uint64
	started   bool
	attempts  []*attemptAccumulator
	byID      map[events.AttemptID]*attemptAccumulator
	nodeLevel nodeLevel
}

// nodeLevel holds facts that carry no known attempt id; they belong to the
// node's last attempt (F3.7 requirement 3).
type nodeLevel struct {
	checks   []Check
	decision string
	usage    *Usage
}

type attemptAccumulator struct {
	attempt  Attempt
	started  time.Time
	finished time.Time
	hasStart bool
	hasEnd   bool
}

func newNodeAccumulator(id string, seq uint64, nodeType string) *nodeAccumulator {
	return &nodeAccumulator{
		node:     Node{NodeID: id, NodeType: nodeType},
		firstSeq: seq,
		byID:     map[events.AttemptID]*attemptAccumulator{},
	}
}

func (n *nodeAccumulator) apply(e events.Event) {
	switch p := e.Payload.(type) {
	case events.NodeReadyPayload:
		n.ready()
	case events.NodeStartedPayload:
		n.started = true
	case events.NodeFinishedPayload:
		n.nodeFinished(p)
	case events.NodeTerminatedPayload:
		n.nodeTerminated(p)
	case events.AttemptStartedPayload:
		n.attemptStarted(e, p)
	case events.AttemptFinishedPayload:
		n.attemptFinished(e, p)
	default:
		n.applyFact(e)
	}
}

// applyFact handles the events that attach to an attempt.
func (n *nodeAccumulator) applyFact(e events.Event) {
	switch p := e.Payload.(type) {
	case events.GateCheckPayload:
		n.gateCheck(e.AttemptID, checkOf(p.CheckID, string(p.Kind), string(p.Verdict), p.Reason, p.DurationNS))
	case events.LegacyGateCheckPayload:
		n.gateCheck(e.AttemptID, checkOf(p.CheckID, p.Kind, p.Verdict, p.Reason, 0))
	case events.ApprovalDecidedPayload:
		n.decision(e.AttemptID, p.Decision)
	case events.ValueRecordedPayload:
		n.value(e, p)
	}
}

func (n *nodeAccumulator) ready() {
	if n.node.Status == "" {
		n.node.Status = statusReady
	}
}

func (n *nodeAccumulator) nodeFinished(p events.NodeFinishedPayload) {
	n.node.Status, n.node.FailureKind = p.Status, p.FailureKind
	n.node.DiagnosticCodes = append([]string(nil), p.DiagnosticCodes...)
	if p.DurationMS != nil {
		d := *p.DurationMS
		n.node.DurationMS = &d
	}
}

func (n *nodeAccumulator) nodeTerminated(p events.NodeTerminatedPayload) {
	n.node.Status, n.node.FailureKind = p.Status, p.FailureKind
	n.node.DiagnosticCodes = append([]string(nil), p.DiagnosticCodes...)
}

func (n *nodeAccumulator) attemptStarted(e events.Event, p events.AttemptStartedPayload) {
	a := &attemptAccumulator{started: e.Timestamp, hasStart: true}
	a.attempt.Number = p.Number
	n.attempts = append(n.attempts, a)
	n.byID[e.AttemptID] = a
}

func (n *nodeAccumulator) attemptFinished(e events.Event, p events.AttemptFinishedPayload) {
	a, ok := n.byID[e.AttemptID]
	if !ok {
		return
	}
	a.attempt.Status, a.attempt.CheckID = p.Outcome, p.CheckID
	a.finished, a.hasEnd = e.Timestamp, true
}

func checkOf(id, kind, verdict, reason string, durationNS int64) Check {
	c := Check{CheckID: id, Kind: kind, Verdict: verdict, Reason: reason}
	if ms := durationNS / int64(time.Millisecond); durationNS > 0 {
		c.DurationMS = &ms
	}
	return c
}

func (n *nodeAccumulator) gateCheck(id events.AttemptID, c Check) {
	if a, ok := n.byID[id]; ok {
		a.attempt.Checks = append(a.attempt.Checks, c)
		return
	}
	n.nodeLevel.checks = append(n.nodeLevel.checks, c)
}

func (n *nodeAccumulator) decision(id events.AttemptID, decision string) {
	if a, ok := n.byID[id]; ok {
		a.attempt.HumanDecision = decision
		return
	}
	n.nodeLevel.decision = decision
}

func (n *nodeAccumulator) value(e events.Event, p events.ValueRecordedPayload) {
	u := usageFromValue(p, n.node.NodeType)
	if u == nil {
		return
	}
	id := p.AttemptID
	if id == "" {
		id = e.AttemptID
	}
	if a, ok := n.byID[id]; ok {
		a.attempt.Usage = u
		return
	}
	n.nodeLevel.usage = u
}

// finish returns the node with its attempts resolved and ordered.
func (n *nodeAccumulator) finish() Node {
	node := n.node
	node.Status = n.lastObservedStatus(node.Status)
	if len(n.attempts) == 0 {
		n.attempts = []*attemptAccumulator{{attempt: Attempt{Number: 1, Status: node.Status, DurationMS: node.DurationMS}}}
	}
	sort.SliceStable(n.attempts, func(i, j int) bool { return n.attempts[i].attempt.Number < n.attempts[j].attempt.Number })
	last := n.attempts[len(n.attempts)-1]
	n.attachNodeLevel(last)
	node.Attempts = make([]Attempt, 0, len(n.attempts))
	for _, a := range n.attempts {
		node.Attempts = append(node.Attempts, a.resolve())
	}
	return node
}

// lastObservedStatus names the state of a node without a terminal event.
func (n *nodeAccumulator) lastObservedStatus(status string) string {
	switch {
	case status != "" && status != statusReady:
		return status
	case n.started:
		return statusRunning
	case status == "":
		return statusPending
	}
	return status
}

func (n *nodeAccumulator) attachNodeLevel(last *attemptAccumulator) {
	last.attempt.Checks = append(last.attempt.Checks, n.nodeLevel.checks...)
	if n.nodeLevel.decision != "" {
		last.attempt.HumanDecision = n.nodeLevel.decision
	}
	if n.nodeLevel.usage != nil {
		last.attempt.Usage = n.nodeLevel.usage
	}
}

func (a *attemptAccumulator) resolve() Attempt {
	out := a.attempt
	if a.hasStart && a.hasEnd {
		if ms := a.finished.Sub(a.started).Milliseconds(); ms >= 0 {
			out.DurationMS = &ms
		}
	}
	if out.Status == "" {
		out.Status = statusRunning
	}
	return out
}
