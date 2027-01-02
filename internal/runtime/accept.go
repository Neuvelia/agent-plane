package runtime

import (
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/domain/run"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// acceptBatchResults runs on the coordinator after worker results are sorted.
// It returns only nodes eligible for another bounded attempt, the first one
// after a red baseline included. The policy and scan facts of all results come
// before the first result is accepted, and the windows that are still open are
// closed after the last one.
func (machine *runMachine) acceptBatchResults(ctx context.Context, definition *graph.Definition, results []completedNode, state *batchState) []string {
	var retry []string
	machine.recordPolicyBlocks(results)
	machine.recordWorkspaceScans(results)
	for _, work := range results {
		if machine.acceptResult(ctx, definition, work, state) {
			retry = append(retry, work.id)
		}
	}
	machine.closeUnscannedWindows(ctx, results, retry)
	return retry
}

// acceptResult records one worker result and ends its node, or reports that the
// node gets another attempt. The policy and scan facts of the result are already
// recorded, and a block they decided is set on work.
func (machine *runMachine) acceptResult(ctx context.Context, definition *graph.Definition, work completedNode, state *batchState) (retry bool) {
	// A workspace check blocks a node run whose process already ran: its
	// outputs are never accepted (requirement 16).
	work = blockedResult(work)
	if work.baseline != nil {
		state.baselines[work.id] = work.baseline
	}
	work = machine.asStopped(ctx, work)
	if work.loopBaseline != nil {
		return machine.acceptBaseline(ctx, work)
	}
	if node := definition.Nodes[work.id]; node.Loop != nil {
		var outcome string
		work, outcome = machine.recordAttempt(ctx, node.Loop, work, state)
		if machine.offersRetry(ctx, node, work, outcome, state) {
			return true
		}
		if outcome == attemptNeedsIntervention {
			machine.failNode(&run.Failure{NodeID: work.id, Kind: run.FailureNeedsIntervention, Err: state.intervention(work.id)})
			return false
		}
		if outcome == attemptRejected {
			work.err = ctx.Err()
		}
		work.check = nil
		work.checkInvalid = false
	}
	work = machine.recordGateCheck(definition, work)
	if work.err != nil {
		machine.endWithError(ctx, work)
		return false
	}
	machine.acceptOutputs(ctx, definition, work)
	return false
}

// recordGateCheck records the observation of a Gate node. A missing, invalid or
// misplaced one becomes the error of the result.
func (machine *runMachine) recordGateCheck(definition *graph.Definition, work completedNode) completedNode {
	if work.check == nil && !work.checkInvalid {
		if definition.Nodes[work.id].Type == "gate" && work.err == nil {
			work.err = errors.New("gate execution missing check observation")
			work.outputs = nil
		}
		return work
	}
	if !validGateObservation(definition, work) {
		work.err = errors.New("invalid or inconsistent gate observation")
		work.outputs = nil
		return work
	}
	machine.appendEvent(events.Event{Type: events.GateCheck, NodeID: work.id, NodeRunID: machine.nodes[work.id].NodeRunID, Payload: *work.check})
	return work
}

// validGateObservation reports whether work is the result of a Gate node whose
// error and outputs agree with its verdict.
func validGateObservation(definition *graph.Definition, work completedNode) bool {
	node := definition.Nodes[work.id]
	if work.checkInvalid || work.check == nil || node.Type != "gate" || work.evidence != nil {
		return false
	}
	switch work.check.Verdict {
	case events.CheckRed:
		return rejectedByGate(work.err) && len(work.outputs) == 0
	case events.CheckGreen:
		return work.err == nil && len(validateNodeOutputs(definition.ID, work.id, node.Outputs, work.outputs)) == 0 && onlyGreenVerdict(work.outputs)
	}
	return true
}

// rejectedByGate reports whether err is the red verdict of a Gate and not, or not
// only, a cancellation.
func rejectedByGate(err error) bool {
	var verdict interface{ GateVerdict() string }
	return errors.As(err, &verdict) && verdict.GateVerdict() == string(events.CheckRed) && !isCancellation(err)
}

// onlyGreenVerdict reports whether outputs hold nothing but a green verdict.
func onlyGreenVerdict(outputs map[string]graph.Value) bool {
	for port, value := range outputs {
		if text, ok := value.AsString(); port != "verdict" || !ok || text != string(events.CheckGreen) {
			return false
		}
	}
	return true
}

// endWithError ends the node of a result that has an error: stopped with the
// run, or failed.
func (machine *runMachine) endWithError(ctx context.Context, work completedNode) {
	if machine.wasStopped(ctx, work) {
		machine.stopNode(work.id)
		return
	}
	if work.timedOut {
		machine.nodes[work.id].Reason = run.CancelNodeTimeout
	}
	machine.failNode(failureOf(work))
}

// failureOf classifies the error of a result; the last rule that applies wins.
func failureOf(work completedNode) *run.Failure {
	failure := &run.Failure{NodeID: work.id, Kind: run.FailureExecutor, Err: work.err}
	if errors.As(work.err, &rejectedError{}) {
		failure.Kind = run.FailureRejected
	}
	var stop *checkStop
	if errors.As(work.err, &stop) {
		failure.Kind = stop.kind
	}
	// The typed cause, not the error text, makes a timeout distinct
	// from a failure (ADR-0028).
	if work.timedOut {
		failure.Kind = run.FailureTimeout
	}
	if work.shutdown {
		failure.Kind = run.FailureShutdown
	}
	if len(work.diagnostics) > 0 {
		failure.Kind = run.FailureOutputContract
		failure.Diagnostics = work.diagnostics
	}
	if work.blocked != nil {
		failure.Kind = run.FailurePolicyBlocked
	}
	return failure
}

// failNode ends the node that failure names as failed.
func (machine *runMachine) failNode(failure *run.Failure) {
	machine.nodes[failure.NodeID].Failure = failure
	machine.transitionNode(failure.NodeID, run.NodeFailed)
}

// acceptOutputs accepts the outputs of a result without an error, integrates an
// isolated unit and ends the node; a step that fails ends it instead.
func (machine *runMachine) acceptOutputs(ctx context.Context, definition *graph.Definition, work completedNode) {
	nodeResult := machine.nodes[work.id]
	diagnostics := validateNodeOutputs(definition.ID, work.id, definition.Nodes[work.id].Outputs, work.outputs)
	if len(diagnostics) > 0 {
		machine.failNode(&run.Failure{NodeID: work.id, Kind: run.FailureOutputContract, Diagnostics: diagnostics})
		return
	}
	machine.outputs[work.id] = copyValues(work.outputs)
	nodeResult.Outputs = sortedPortValues(work.outputs)
	if err := machine.adoptUnitValues(work.id); err != nil {
		machine.failNode(&run.Failure{NodeID: work.id, Kind: run.FailureScheduler, Err: err})
		return
	}
	if machine.isolation.nodes[work.id] && machine.logLost() {
		// A resume can undo at most one integration its log does not show (FR6).
		machine.endUnlogged(ctx, work.id)
		return
	}
	if machine.isolation.nodes[work.id] && !machine.integrateIsolated(ctx, work.id, nodeResult.AcceptedAttemptID) {
		return
	}
	if work.evidence != nil {
		machine.appendEvent(events.Event{Type: events.NodeEvidence, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, Payload: *work.evidence})
	}
	acceptedAttempt := work.attemptID
	if nodeResult.AcceptedAttemptID != "" {
		acceptedAttempt = nodeResult.AcceptedAttemptID // matches AcceptedProvenance
	}
	machine.recordAcceptedOutputs(work.id, acceptedAttempt)
	machine.keepAcceptedOutputs(work.id)
	machine.transitionNode(work.id, run.NodeSucceeded)
}

// adoptUnitValues replaces the outputs of an enrolled unit with the values it
// accepted; any other node keeps its own.
func (machine *runMachine) adoptUnitValues(id string) error {
	unit := machine.units[id]
	if unit == nil {
		return nil
	}
	values, ports, err := machine.units.acceptedValues(id)
	if err != nil {
		return err
	}
	machine.outputs[id] = values
	machine.nodes[id].Outputs = ports
	machine.nodes[id].AcceptedAttemptID = unit.accepted
	return nil
}
