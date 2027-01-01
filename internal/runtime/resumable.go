package runtime

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// AcceptedValues is the port behind --resumable (F3.3 FR4, ADR-0070 decision 4).
// The composition root supplies a store-backed value for exactly one run.
type AcceptedValues interface {
	// KeepValue stores one accepted value and returns the content hash a resume
	// reads it back by. It returns only when the value is durable.
	KeepValue(value graph.Value) (string, error)
}

// errLogLost ends a resumable run whose event log can no longer be written.
var errLogLost error = logLostError{}

type logLostError struct{}

func (logLostError) Error() string {
	return "the event log could not be written; a resumable run starts nothing that its log would not show"
}

// DiagnosticCode names the cause in terminal facts.
func (logLostError) DiagnosticCode() string { return "E_EVENT_LOG_LOST" }

// logLost reports that a resumable run must start nothing more. A resume decides
// from the log what already ran, so work the log does not show would run twice
// (F3.3 "Complete log"). Other runs continue after a persist error (F2.9).
func (m *runMachine) logLost() bool {
	return m.acceptedValues != nil && m.emitter.PersistError() != nil
}

// endUnlogged fails a running node before a step that the log would not show: its
// start, its baseline, its next attempt or the integration of its worktree. A
// scan window that earlier attempts left open is closed as not completed. In a
// suspended run the node was being stopped anyway and stays without an end.
func (m *runMachine) endUnlogged(ctx context.Context, id string) {
	if m.suspending() {
		return
	}
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailureScheduler, Err: errLogLost}
	m.transitionNode(id, run.NodeFailed)
	m.closeUnscannedWindow(ctx, id)
}

// keepAcceptedOutputs stores the outputs of a node before its succeeded
// transition, whose node_finished then names them. A value that cannot be stored
// has no value_ref: the node did its work and stays accepted. A resume that
// needs the value for a remaining node is refused (E_RESUME_VALUES_MISSING); one
// that needs it for a graph output only ends the run as failed (F3.3-Q13). The
// port reports the cause to the operator.
func (m *runMachine) keepAcceptedOutputs(id string) {
	if m.acceptedValues == nil || m.logLost() {
		return
	}
	for _, port := range m.nodes[id].Outputs {
		hash, err := m.acceptedValues.KeepValue(port.Value)
		if err != nil {
			continue
		}
		if m.valueRefs[id] == nil {
			m.valueRefs[id] = map[string]string{}
		}
		m.valueRefs[id][port.Name] = hash
	}
}
