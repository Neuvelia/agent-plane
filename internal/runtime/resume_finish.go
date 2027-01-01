package runtime

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// finishOnly ends the run without starting a node (F3.3 FR3). It reads no value,
// resolves no secret and needs no executor. The cancel is closed from the start:
// the plan decides how the run ends and no cancel_requested is appended.
func (r resumedRun) finishOnly(ctx context.Context) (run.Result, error) {
	r.Outputs = nil
	m, err := r.machine(ctx)
	if err != nil {
		return run.Result{}, err
	}
	finish := r.Plan.Finish
	m.definition = r.definition
	m.cancelMu.Lock()
	m.runEnded = true
	m.cancelSent, m.cancelReason = finish.CancelReason() != "", finish.CancelReason()
	r.options.CancelHandle.attach(m)
	m.recordResumed(r.Plan)
	m.cancelMu.Unlock()
	m.endUnfinished(r)
	r.releaseAtFinish(ctx, m)
	if finish.State() == run.RunFailed {
		m.takeFailure()
		m.skipUnstarted()
	} else {
		for _, id := range r.Plan.Pending {
			m.nodes[id].Reason = finish.CancelReason()
		}
		m.cancelUnstarted()
	}
	if unrecorded := r.Plan.Finish.UnrecordedOutputs(); len(unrecorded) > 0 {
		var sources []string
		for _, value := range unrecorded {
			sources = append(sources, value.NodeID+".outputs."+value.Port)
		}
		m.result.Failure = unrecordedOutputs(r.definition, sources)
	}
	m.finish(ctx, finish.State())
	return m.snapshot(), nil
}

// endUnfinished ends the uncertain and waiting nodes as cancelled, under the
// node run that started. An open attempt ends first. The reason is the run's
// cancel reason; a failed run without one cancelled them for a failed sibling.
// A run that fails for a graph output without a recorded value has neither, so
// the reason is left empty (F3.3-Q13).
func (m *runMachine) endUnfinished(r resumedRun) {
	reason := r.Plan.Finish.CancelReason()
	if reason == "" {
		reason = r.recorded.Cancel
	}
	m.noCancelCause = reason == "" && len(r.Plan.Finish.UnrecordedOutputs()) > 0
	if reason == "" && !m.noCancelCause {
		reason = run.CancelSiblingFailed
	}
	unfinished := slices.Concat(r.Plan.Uncertain, r.Plan.Waiting)
	slices.Sort(unfinished)
	for _, id := range unfinished {
		recorded, node := r.recorded.Nodes[id], m.nodes[id]
		node.NodeRunID, node.State, node.Reason = recorded.NodeRunID, run.NodeRunning, reason
		m.nodeStarted[id] = m.clock.Now().Add(-recorded.RanFor)
		if recorded.OpenAttempt != "" {
			m.appendEvent(events.Event{Type: events.AttemptFinished, NodeID: id, NodeRunID: node.NodeRunID, AttemptID: recorded.OpenAttempt, Payload: events.AttemptFinishedPayload{Outcome: "cancelled", CheckID: recorded.OpenCheckID}})
		}
		m.transitionNode(id, run.NodeCancelled)
	}
}

// unrecordedOutputs is the graph_output failure of a finishing resume. The log
// does not say why a value is absent, so the message is neutral (F3.3-Q12).
func unrecordedOutputs(definition *graph.Definition, sources []string) *run.Failure {
	failure := &run.Failure{Kind: run.FailureGraphOutput}
	for _, name := range slices.Sorted(maps.Keys(definition.Outputs)) {
		from := string(definition.Outputs[name].From)
		if !slices.Contains(sources, from) {
			continue
		}
		failure.Diagnostics = append(failure.Diagnostics, graph.Diagnostic{
			Severity: graph.SeverityError, Code: "E_GRAPH_OUTPUT_UNRECORDED", GraphID: graph.ShownName(definition.ID),
			Location:   graph.DiagnosticLocation{Path: graph.FieldPath("outputs", name, "from")},
			Message:    fmt.Sprintf("graph output %q has no recorded value", graph.ShownName(name)),
			Suggestion: "no resume can produce it; start a new run",
		})
	}
	return failure
}
