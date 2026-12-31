package runexport

import (
	"sort"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// nodeAccumulator accumulates the events of one node.
type nodeAccumulator struct {
	node     Node
	firstSeq uint64
	// runs are the node runs in log order. There is more than one only when a
	// resume gave the node a new run (F3.3, ADR-0070); every run but the last
	// is then abandoned.
	runs []*nodeRun
	byID map[events.AttemptID]*attemptAccumulator
}

// nodeRun is what one node run recorded.
type nodeRun struct {
	id       events.NodeRunID
	started  bool
	attempts []*attemptAccumulator
	level    nodeLevel
}

// nodeLevel holds facts that carry no known attempt id; they belong to the
// last attempt of their node run (F3.7 requirement 3).
type nodeLevel struct {
	checks   []Check
	decision string
	usage    *Usage
	// reported is the usage of a usage_recorded event (ADR-0105).
	reported *Usage
}

type attemptAccumulator struct {
	attempt Attempt
	// reported is the usage of the attempt's usage_recorded event; attempt.Usage
	// holds that of a recorded usage output until resolve.
	reported *Usage
	started  time.Time
	finished time.Time
	// segment counts the run_resumed events before the attempt started.
	segment  int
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

// apply adds one event. segment is the number of run_resumed events before it.
func (n *nodeAccumulator) apply(e events.Event, segment int) {
	r := n.runOf(e.NodeRunID)
	switch p := e.Payload.(type) {
	case events.NodeReadyPayload:
		n.ready()
	case events.NodeStartedPayload:
		r.started = true
	case events.NodeFinishedPayload:
		n.nodeFinished(p)
	case events.NodeTerminatedPayload:
		n.nodeTerminated(p)
	case events.AttemptStartedPayload:
		n.attemptStarted(r, e, p, segment)
	case events.AttemptFinishedPayload:
		n.attemptFinished(e, p, segment)
	default:
		n.applyFact(r, e)
	}
}

// runOf returns the node run with id, adding it when it is new. An event
// without an id belongs to the latest one.
func (n *nodeAccumulator) runOf(id events.NodeRunID) *nodeRun {
	for _, r := range n.runs {
		if r.id == id {
			return r
		}
	}
	if id == "" && len(n.runs) > 0 {
		return n.runs[len(n.runs)-1]
	}
	r := &nodeRun{id: id}
	n.runs = append(n.runs, r)
	return r
}

// applyFact handles the events that attach to an attempt.
func (n *nodeAccumulator) applyFact(r *nodeRun, e events.Event) {
	switch p := e.Payload.(type) {
	case events.GateCheckPayload:
		n.gateCheck(r, e.AttemptID, checkOf(p.CheckID, string(p.Kind), string(p.Verdict), p.Reason, p.DurationNS))
	case events.LegacyGateCheckPayload:
		n.gateCheck(r, e.AttemptID, checkOf(p.CheckID, p.Kind, p.Verdict, p.Reason, 0))
	case events.ApprovalDecidedPayload:
		n.decision(r, e.AttemptID, p.Decision)
	case events.ValueRecordedPayload:
		n.value(r, e, p)
	case events.UsageRecordedPayload:
		n.reported(r, e.AttemptID, p)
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

func (n *nodeAccumulator) attemptStarted(r *nodeRun, e events.Event, p events.AttemptStartedPayload, segment int) {
	a := &attemptAccumulator{started: e.Timestamp, hasStart: true, segment: segment}
	a.attempt.Number = p.Number
	r.attempts = append(r.attempts, a)
	n.byID[e.AttemptID] = a
}

// attemptFinished records the outcome and the attempt's own duration_ms. A log
// without it (schema 25 or older) falls back to the two timestamps. An end
// written after a resume says nothing about how long the attempt ran: the time
// between the two processes lies in between, so the duration stays unknown.
func (n *nodeAccumulator) attemptFinished(e events.Event, p events.AttemptFinishedPayload, segment int) {
	a, ok := n.byID[e.AttemptID]
	if !ok {
		return
	}
	a.attempt.Status, a.attempt.CheckID = p.Outcome, p.CheckID
	if a.segment == segment && p.DurationMS != nil {
		d := *p.DurationMS
		a.attempt.DurationMS = &d
	}
	a.finished, a.hasEnd = e.Timestamp, a.segment == segment
}

func checkOf(id, kind, verdict, reason string, durationNS int64) Check {
	c := Check{CheckID: id, Kind: kind, Verdict: verdict, Reason: reason}
	if ms := durationNS / int64(time.Millisecond); durationNS > 0 {
		c.DurationMS = &ms
	}
	return c
}

func (n *nodeAccumulator) gateCheck(r *nodeRun, id events.AttemptID, c Check) {
	if a, ok := n.byID[id]; ok {
		a.attempt.Checks = append(a.attempt.Checks, c)
		return
	}
	r.level.checks = append(r.level.checks, c)
}

func (n *nodeAccumulator) decision(r *nodeRun, id events.AttemptID, decision string) {
	if a, ok := n.byID[id]; ok {
		a.attempt.HumanDecision = decision
		return
	}
	r.level.decision = decision
}

func (n *nodeAccumulator) value(r *nodeRun, e events.Event, p events.ValueRecordedPayload) {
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
	r.level.usage = u
}

// reported takes the usage of a usage_recorded event. A later one replaces it:
// nothing is added up.
func (n *nodeAccumulator) reported(r *nodeRun, id events.AttemptID, p events.UsageRecordedPayload) {
	u := usageFromEvent(p)
	if a, ok := n.byID[id]; ok {
		a.reported = u
		return
	}
	r.level.reported = u
}

// finish returns the node with its attempts resolved: node run after node run,
// and by number within one.
func (n *nodeAccumulator) finish() Node {
	node := n.node
	node.Status = n.lastObservedStatus(node.Status)
	node.Attempts = []Attempt{}
	for i, r := range n.runs {
		if i < len(n.runs)-1 {
			node.Attempts = append(node.Attempts, r.abandoned()...)
			continue
		}
		synthetic := Attempt{Number: 1, Status: node.Status, DurationMS: node.DurationMS}
		node.Attempts = append(node.Attempts, r.resolve(synthetic)...)
	}
	return node
}

// resolve returns the attempts of the node run with its node-level facts on the
// last one. A node run without attempt events is the one attempt synthetic.
func (r *nodeRun) resolve(synthetic Attempt) []Attempt {
	if len(r.attempts) == 0 {
		r.attempts = []*attemptAccumulator{{attempt: synthetic}}
	}
	sort.SliceStable(r.attempts, func(i, j int) bool { return r.attempts[i].attempt.Number < r.attempts[j].attempt.Number })
	r.level.attachTo(r.attempts[len(r.attempts)-1])
	out := make([]Attempt, 0, len(r.attempts))
	for _, a := range r.attempts {
		out = append(out, a.resolve())
	}
	return out
}

// abandoned returns the attempts of a node run that a later one replaced. An
// attempt that recorded no outcome can never get one, so it reads cancelled.
// One without attempt events is one cancelled attempt, unless it never started
// and recorded no node-level fact: then nothing ran and it has none.
func (r *nodeRun) abandoned() []Attempt {
	if !r.started && len(r.attempts) == 0 && r.level.empty() {
		return nil
	}
	for _, a := range r.attempts {
		if a.attempt.Status == "" {
			a.attempt.Status = statusCancelled
		}
	}
	out := r.resolve(Attempt{Number: 1, Status: statusCancelled})
	for i := range out {
		out[i].abandoned = true
	}
	return out
}

func (l nodeLevel) empty() bool {
	return len(l.checks) == 0 && l.decision == "" && l.usage == nil && l.reported == nil
}

func (l nodeLevel) attachTo(target *attemptAccumulator) {
	a := &target.attempt
	if l.reported != nil {
		target.reported = l.reported
	}
	a.Checks = append(a.Checks, l.checks...)
	if l.decision != "" {
		a.HumanDecision = l.decision
	}
	if l.usage != nil {
		a.Usage = l.usage
	}
}

// lastObservedStatus names the state of a node without a terminal event. Only
// its current node run can be running; an abandoned one has ended.
func (n *nodeAccumulator) lastObservedStatus(status string) string {
	switch {
	case status != "" && status != statusReady:
		return status
	case len(n.runs) > 0 && n.runs[len(n.runs)-1].started:
		return statusRunning
	case status == "":
		return statusPending
	}
	return status
}

func (a *attemptAccumulator) resolve() Attempt {
	out := a.attempt
	out.Usage = preferReported(out.Usage, a.reported)
	if out.DurationMS == nil && a.hasStart && a.hasEnd {
		// Check the sign before rounding a sub-millisecond rollback to zero.
		if elapsed := a.finished.Sub(a.started); elapsed >= 0 {
			ms := elapsed.Milliseconds()
			out.DurationMS = &ms
		}
	}
	if out.Status == "" {
		out.Status = statusRunning
	}
	return out
}
