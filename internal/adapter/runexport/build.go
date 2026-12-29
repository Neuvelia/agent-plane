package runexport

import (
	"errors"
	"sort"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

const (
	statusInterrupted = "interrupted"
	statusRunning     = "running"
	statusCancelled   = "cancelled"
	statusReady       = "ready"
	statusPending     = "pending"
)

// ErrNoEvents is returned when Input has no events to derive a run from.
var ErrNoEvents = errors.New("runexport: run has no events")

// ErrRunning is returned for a run that is still being written; it is not
// exportable until it finishes (F3.7 requirement 2).
var ErrRunning = errors.New("runexport: run is still running")

// Build derives the export model from the events of one run. It is
// deterministic: nodes follow the sequence of their first event; attempts
// follow their node run in log order, then their number. Events of unknown type
// and fields it does not read are ignored.
func Build(in Input) (Run, error) {
	if len(in.Events) == 0 {
		return Run{}, ErrNoEvents
	}
	if in.Status == statusRunning {
		return Run{}, ErrRunning
	}
	b := newBuilder(in)
	for _, e := range in.Events {
		b.add(e)
	}
	return b.run(), nil
}

type builder struct {
	in      Input
	summary Run
	nodes   map[string]*nodeAccumulator
	order   []*nodeAccumulator
	// segment counts the run_resumed events read so far.
	segment int
}

func newBuilder(in Input) *builder {
	return &builder{in: in, nodes: map[string]*nodeAccumulator{}}
}

func (b *builder) add(e events.Event) {
	b.noteEnvelope(e)
	switch p := e.Payload.(type) {
	case events.RunStartedPayload:
		b.runStarted(e, p)
	case events.RunFinishedPayload:
		b.runFinished(e, p)
	case events.RunResumedPayload:
		b.segment++
	}
	if e.NodeID == "" {
		return
	}
	b.node(e).apply(e, b.segment)
}

func (b *builder) noteEnvelope(e events.Event) {
	r := &b.summary
	if r.RunID == "" {
		r.RunID, r.GraphID, r.GraphVersion = string(e.RunID), e.GraphID, e.GraphVersion
	}
	if e.SchemaVersion > 0 && (r.EventSchema.Min == 0 || e.SchemaVersion < r.EventSchema.Min) {
		r.EventSchema.Min = e.SchemaVersion
	}
	if e.SchemaVersion > r.EventSchema.Max {
		r.EventSchema.Max = e.SchemaVersion
	}
}

func (b *builder) runStarted(e events.Event, p events.RunStartedPayload) {
	t := e.Timestamp
	b.summary.StartedAt = &t
	b.summary.RuntimeVersion = p.RuntimeVersion
	b.summary.Repo = Repo{Name: p.RepoName, ID: p.RepoID, Branch: p.RepoBranch, Commit: p.RepoCommit}
}

func (b *builder) runFinished(e events.Event, p events.RunFinishedPayload) {
	t, d := e.Timestamp, p.DurationMS
	b.summary.FinishedAt, b.summary.DurationMS, b.summary.Status = &t, &d, p.Status
	// Only a code from the closed vocabulary is exported, so no free text
	// from a hand-edited log reaches the document (ADR-0075 amendment, #335).
	if events.ValidReason(p.Reason) {
		b.summary.Reason = p.Reason
	}
}

func (b *builder) node(e events.Event) *nodeAccumulator {
	n, ok := b.nodes[e.NodeID]
	if !ok {
		n = newNodeAccumulator(e.NodeID, e.Sequence, b.in.NodeTypes[e.NodeID])
		b.nodes[e.NodeID] = n
		b.order = append(b.order, n)
	}
	return n
}

func (b *builder) run() Run {
	r := b.summary
	if r.Status == "" {
		r.Status = b.in.Status
	}
	if r.Status == "" {
		r.Status = statusInterrupted
	}
	r.Truncated = b.in.Truncated
	sort.SliceStable(b.order, func(i, j int) bool { return b.order[i].firstSeq < b.order[j].firstSeq })
	r.Nodes = make([]Node, 0, len(b.order))
	for _, n := range b.order {
		r.Nodes = append(r.Nodes, n.finish())
	}
	return r
}
