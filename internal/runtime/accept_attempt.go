package runtime

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Outcomes of an attempt, as attempt_finished records them.
const (
	attemptAccepted          = "accepted"
	attemptRejected          = "rejected"
	attemptCancelled         = "cancelled"
	attemptTimeout           = "timeout"
	attemptExecutionError    = "execution_error"
	attemptNeedsIntervention = "needs_intervention"
)

// recordAttempt records the facts of a finished attempt up to its
// attempt_finished. It returns the outcome and the result as the verdict leaves
// it: the evidence is recorded, and a unit that could not be published has an
// error in place of its check.
func (machine *runMachine) recordAttempt(ctx context.Context, loop *graph.LoopDefinition, work completedNode, state *batchState) (completedNode, string) {
	nodeRunID := machine.nodes[work.id].NodeRunID
	outcome := machine.uncheckedOutcome(ctx, work)
	if work.check != nil && !work.checkInvalid {
		machine.appendEvent(events.Event{Type: events.GateCheck, NodeID: work.id, NodeRunID: nodeRunID, AttemptID: work.attemptID, Payload: events.CloneGate(*work.check)})
		work = machine.publishUnit(work)
		if work.check != nil {
			work, outcome = judgeAttempt(ctx, loop, work, state, outcome)
		}
	}
	outcome = machine.blockedOutcome(ctx, work, outcome)
	if work.evidence != nil {
		machine.appendEvent(events.Event{Type: events.NodeEvidence, NodeID: work.id, NodeRunID: nodeRunID, AttemptID: work.attemptID, Payload: *work.evidence})
		work.evidence = nil
	}
	machine.emitAttemptDiff(work.id, work.attemptID, work.diff)
	state.keepDiff(work)
	checkID := ""
	if work.check != nil {
		checkID = work.check.CheckID
	}
	machine.appendEvent(events.Event{Type: events.AttemptFinished, NodeID: work.id, NodeRunID: nodeRunID, AttemptID: work.attemptID, Payload: events.AttemptFinishedPayload{Outcome: outcome, CheckID: checkID, DurationMS: ranFor(state.started[work.id], work.endedAt)}})
	return work, outcome
}

// uncheckedOutcome is the outcome of an attempt as long as no valid check says
// otherwise.
func (machine *runMachine) uncheckedOutcome(ctx context.Context, work completedNode) string {
	outcome := attemptExecutionError
	if machine.wasStopped(ctx, work) {
		outcome = attemptCancelled
	}
	if work.timedOut && ctx.Err() == nil {
		outcome = attemptTimeout
	}
	return outcome
}

// publishUnit publishes the candidate outputs of a unit with their check and
// records the envelope. When that fails, the error replaces outputs and check.
func (machine *runMachine) publishUnit(work completedNode) completedNode {
	if machine.units[work.id] == nil || work.blocked != nil || work.unverified {
		return work
	}
	envelope, err := machine.units.envelope(work.id, work.attemptID, *work.check)
	if err == nil {
		err = machine.units.publish(envelope, *work.check, work.outputs)
	}
	if err != nil {
		work.err, work.outputs = err, nil
		work.check, work.checkInvalid = nil, true
		return work
	}
	machine.appendEvent(events.Event{Type: events.ReturnEnvelope, NodeID: work.id, NodeRunID: machine.nodes[work.id].NodeRunID, AttemptID: work.attemptID, Payload: envelope})
	return work
}

// judgeAttempt derives the outcome of an attempt from its valid check; unchecked
// is the outcome without one.
func judgeAttempt(ctx context.Context, loop *graph.LoopDefinition, work completedNode, state *batchState, unchecked string) (completedNode, string) {
	switch work.check.Verdict {
	case events.CheckGreen:
		return work, attemptAccepted
	case events.CheckRed:
	default:
		return work, unchecked
	}
	outcome := attemptRejected
	if reason := brokenCheckReason(work.check); reason != "" && work.blocked == nil && !work.unverified {
		// No correction can help: the loop ends here, without
		// another attempt or tier.
		outcome = attemptExecutionError
		work.err = &checkStop{kind: run.FailureCheckBroken, reason: reason}
	} else if state.exhausted(work.id, loop, work.check) {
		outcome = attemptNeedsIntervention
	}
	if ctx.Err() != nil {
		outcome = attemptCancelled
		work.err = ctx.Err()
	}
	return work, outcome
}

// blockedOutcome corrects outcome for an attempt that the policy blocked or whose
// writes could not be checked. It ends the loop at once: no retry, no acceptance
// (decision 2 of #414); its Gate check, if one ran, stays recorded.
func (machine *runMachine) blockedOutcome(ctx context.Context, work completedNode, outcome string) string {
	switch {
	case work.unverified && ctx.Err() != nil && !machine.failedByFinding(ctx, work):
		return attemptCancelled // the check of the attempt's changes was cut short
	case (work.blocked != nil || work.unverified) && outcome != attemptCancelled:
		return attemptExecutionError
	}
	return outcome
}

// keepDiff keeps the after snapshot of a captured attempt as the before snapshot
// of the next one.
func (s *batchState) keepDiff(work completedNode) {
	switch {
	case work.diff == nil:
	case work.diff.after == nil:
		delete(s.diffs, work.id)
	default:
		s.diffs[work.id] = work.diff.after
	}
}

// offersRetry reports whether the recorded attempt is followed by another one,
// and prepares the feedback that one gets.
func (machine *runMachine) offersRetry(ctx context.Context, node graph.NodeDefinition, work completedNode, outcome string, state *batchState) bool {
	// A timed-out attempt consumes one attempt of the budget and has no
	// CheckResult, so the next attempt gets no feedback (F3.4 Q3). A unit
	// closes the attempt without an envelope: there is no verdict.
	if outcome == attemptTimeout {
		return machine.retryTimedOut(work, node, state)
	}
	if outcome != attemptRejected || ctx.Err() != nil {
		return false
	}
	state.feedbacks[work.id] = &run.CorrectionFeedback{PreviousAttemptID: work.attemptID, CheckResult: events.CloneGate(*work.check), IntendedScope: originalScope(node)}
	return true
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
