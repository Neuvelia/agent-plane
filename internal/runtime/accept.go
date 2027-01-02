package runtime

import (
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/domain/run"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// acceptResult records the result of one node run on the coordinator, with no
// fact of another node in between, and closes the scan window of a node that
// gets no other attempt. It reports whether the node is eligible for one, the
// first one after a red baseline included.
func (machine *runMachine) acceptResult(ctx context.Context, definition *graph.Definition, work completedNode, state *batchState) bool {
	machine.recordPolicyBlock(work)
	machine.recordWorkspaceScan(&work)
	if machine.settleResult(ctx, definition, work, state) {
		return true
	}
	machine.closeUnscannedWindow(ctx, work.id)
	return false
}

// settleResult accepts the work, offers the node another attempt (true) or ends
// it, after the policy and scan facts of the work were recorded.
//
//nolint:gocognit,gocyclo,funlen,nestif,goconst // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (machine *runMachine) settleResult(ctx context.Context, definition *graph.Definition, work completedNode, state *batchState) bool {
	// A workspace check blocks a node run whose process already ran: its
	// outputs are never accepted (requirement 16).
	work = blockedResult(work)
	if work.baseline != nil {
		state.baselines[work.id] = work.baseline
	}
	nodeResult := machine.nodes[work.id]
	work = machine.asStopped(ctx, work)
	if work.loopBaseline != nil {
		return machine.acceptBaseline(ctx, work)
	}
	if definition.Nodes[work.id].Loop != nil {
		outcome := "execution_error"
		if machine.wasStopped(ctx, work) {
			outcome = "cancelled"
		}
		if work.timedOut && ctx.Err() == nil {
			outcome = "timeout"
		}
		if work.check != nil && !work.checkInvalid {
			machine.appendEvent(events.Event{Type: events.GateCheck, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, AttemptID: work.attemptID, Payload: events.CloneGate(*work.check)})
			if machine.units[work.id] != nil && work.blocked == nil && !work.unverified {
				envelope, err := machine.units.envelope(work.id, work.attemptID, *work.check)
				if err == nil {
					err = machine.units.publish(envelope, *work.check, work.outputs)
				}
				if err != nil {
					work.err = err
					work.outputs = nil
					work.check = nil
					work.checkInvalid = true
				} else {
					machine.appendEvent(events.Event{Type: events.ReturnEnvelope, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, AttemptID: work.attemptID, Payload: envelope})
				}
			}
			if work.check != nil && work.check.Verdict == "red" {
				outcome = "rejected"
				if reason := brokenCheckReason(work.check); reason != "" && work.blocked == nil && !work.unverified {
					// No correction can help: the loop ends here, without
					// another attempt or tier.
					outcome = "execution_error"
					work.err = &checkStop{kind: run.FailureCheckBroken, reason: reason}
				} else if state.exhausted(work.id, definition.Nodes[work.id].Loop, work.check) {
					outcome = "needs_intervention"
				}
				if ctx.Err() != nil {
					outcome = "cancelled"
					work.err = ctx.Err()
				}
			}
			if work.check != nil && work.check.Verdict == "green" {
				outcome = "accepted"
			}
		}
		// A blocked attempt ends the loop at once: no retry, no acceptance
		// (decision 2 of #414); its Gate check, if one ran, stays recorded.
		switch {
		case work.unverified && ctx.Err() != nil && !machine.failedByFinding(ctx, work):
			outcome = "cancelled" // the check of the attempt's changes was cut short
		case (work.blocked != nil || work.unverified) && outcome != "cancelled":
			outcome = "execution_error"
		}
		if work.evidence != nil {
			machine.appendEvent(events.Event{Type: events.NodeEvidence, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, AttemptID: work.attemptID, Payload: *work.evidence})
			work.evidence = nil
		}
		machine.emitAttemptDiff(work.id, work.attemptID, work.diff)
		if work.diff != nil {
			if work.diff.after == nil {
				delete(state.diffs, work.id)
			} else {
				state.diffs[work.id] = work.diff.after
			}
		}
		checkID := ""
		if work.check != nil {
			checkID = work.check.CheckID
		}
		machine.appendEvent(events.Event{Type: events.AttemptFinished, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, AttemptID: work.attemptID, Payload: events.AttemptFinishedPayload{Outcome: outcome, CheckID: checkID, DurationMS: ranFor(state.started[work.id], work.endedAt)}})
		// A timed-out attempt consumes one attempt of the budget and has no
		// CheckResult, so the next attempt gets no feedback (F3.4 Q3). A unit
		// closes the attempt without an envelope: there is no verdict.
		if outcome == "timeout" && machine.retryTimedOut(work, definition.Nodes[work.id], state) {
			return true
		}
		if outcome == "rejected" && ctx.Err() == nil {
			state.feedbacks[work.id] = &run.CorrectionFeedback{PreviousAttemptID: work.attemptID, CheckResult: events.CloneGate(*work.check), IntendedScope: originalScope(definition.Nodes[work.id])}
			return true
		}
		if outcome == "needs_intervention" {
			nodeResult.Failure = &run.Failure{NodeID: work.id, Kind: run.FailureNeedsIntervention, Err: state.intervention(work.id)}
			machine.transitionNode(work.id, run.NodeFailed)
			return false
		}
		if outcome == "rejected" {
			work.err = ctx.Err()
		}
		work.check = nil
		work.checkInvalid = false
	}
	if work.check != nil || work.checkInvalid {
		valid := !work.checkInvalid && work.check != nil && definition.Nodes[work.id].Type == "gate" && work.evidence == nil
		if valid && work.check.Verdict == "red" {
			var verdict interface{ GateVerdict() string }
			valid = errors.As(work.err, &verdict) && verdict.GateVerdict() == "red" && len(work.outputs) == 0 && !errors.Is(work.err, context.Canceled) && !errors.Is(work.err, context.DeadlineExceeded)
		}
		if valid && work.check.Verdict == "green" {
			valid = work.err == nil && len(validateNodeOutputs(definition.ID, work.id, definition.Nodes[work.id].Outputs, work.outputs)) == 0
			for k, v := range work.outputs {
				t, ok := v.AsString()
				valid = valid && k == "verdict" && ok && t == "green"
			}
		}
		if !valid {
			work.err = errors.New("invalid or inconsistent gate observation")
			work.outputs = nil
		} else {
			machine.appendEvent(events.Event{Type: events.GateCheck, NodeID: work.id, NodeRunID: nodeResult.NodeRunID, Payload: *work.check})
		}
	} else if definition.Nodes[work.id].Type == "gate" && work.err == nil {
		work.err = errors.New("gate execution missing check observation")
		work.outputs = nil
	}
	if work.err != nil {
		if machine.wasStopped(ctx, work) {
			machine.stopNode(work.id)
		} else {
			nodeResult.Failure = &run.Failure{NodeID: work.id, Kind: run.FailureExecutor, Err: work.err}
			if errors.As(work.err, &rejectedError{}) {
				nodeResult.Failure.Kind = run.FailureRejected
			}
			var stop *checkStop
			if errors.As(work.err, &stop) {
				nodeResult.Failure.Kind = stop.kind
			}
			// The typed cause, not the error text, makes a timeout distinct
			// from a failure (ADR-0028).
			if work.timedOut {
				nodeResult.Failure.Kind = run.FailureTimeout
				nodeResult.Reason = run.CancelNodeTimeout
			}
			if work.shutdown {
				nodeResult.Failure.Kind = run.FailureShutdown
			}
			if len(work.diagnostics) > 0 {
				nodeResult.Failure.Kind = run.FailureOutputContract
				nodeResult.Failure.Diagnostics = work.diagnostics
			}
			if work.blocked != nil {
				nodeResult.Failure.Kind = run.FailurePolicyBlocked
			}
			machine.transitionNode(work.id, run.NodeFailed)
		}
		return false
	}
	diagnostics := validateNodeOutputs(definition.ID, work.id, definition.Nodes[work.id].Outputs, work.outputs)
	if len(diagnostics) > 0 {
		nodeResult.Failure = &run.Failure{NodeID: work.id, Kind: run.FailureOutputContract, Diagnostics: diagnostics}
		machine.transitionNode(work.id, run.NodeFailed)
		return false
	}
	machine.outputs[work.id] = copyValues(work.outputs)
	nodeResult.Outputs = sortedPortValues(work.outputs)
	if u := machine.units[work.id]; u != nil {
		values, ports, err := machine.units.acceptedValues(work.id)
		if err != nil {
			nodeResult.Failure = &run.Failure{NodeID: work.id, Kind: run.FailureScheduler, Err: err}
			machine.transitionNode(work.id, run.NodeFailed)
			return false
		}
		machine.outputs[work.id] = values
		nodeResult.Outputs = ports
		nodeResult.AcceptedAttemptID = u.accepted
	}
	if machine.isolation.nodes[work.id] && machine.logLost() {
		// A resume can undo at most one integration its log does not show (FR6).
		machine.endUnlogged(ctx, work.id)
		return false
	}
	if machine.isolation.nodes[work.id] && !machine.integrateIsolated(ctx, work.id, nodeResult.AcceptedAttemptID) {
		return false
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
	return false
}

// retryTimedOut reports whether a live run gives the timed-out attempt of work
// another attempt: the executor returned (it was not abandoned) and budget
// remains. It clears the feedback and closes a unit's attempt.
func (machine *runMachine) retryTimedOut(work completedNode, node graph.NodeDefinition, state *batchState) bool {
	if work.shutdown || state.exhausted(work.id, node.Loop, nil) {
		return false
	}
	if machine.units[work.id] != nil && machine.units.closeUnchecked(work.id, work.attemptID) != nil {
		return false
	}
	delete(state.feedbacks, work.id)
	return true
}
