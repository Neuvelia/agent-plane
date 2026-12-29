package runtime

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Suspension (ADR-0091): a hangup stops a run that a resume can continue like a
// cancel, but does not end it. run_interrupted takes the place of the run-scoped
// cancel_requested, a node that was stopped gets no end, and there is no
// run_finished unless a node failed by itself.

// refuseHungUpStart keeps a resumable run that hung up during its checks from
// recording anything. Every other cancellation is recorded by the run itself.
func refuseHungUpStart(ctx context.Context, options Options) error {
	if options.AcceptedValues == nil || !run.IsHangup(context.Cause(ctx)) {
		return nil
	}
	return ctx.Err()
}

// suspending reports whether a hangup suspends the run. The first cause decides:
// a cancel that was recorded before, or a run that has ended, is never
// suspended, and a suspended run stays so. The first call that sees the hangup
// records it.
func (m *runMachine) suspending() bool {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	return m.suspendOnHangup()
}

// suspendOnHangup is suspending for a caller that holds cancelMu. Like a cancel,
// the fact counts as recorded even when persisting it failed. A run with
// workspace views cannot be resumed (F3.1b), so it is never suspended.
func (m *runMachine) suspendOnHangup() bool {
	if m.suspended || m.cancelSent || m.runEnded || m.acceptedValues == nil || len(m.isolation.views) > 0 || m.ctx == nil || !run.IsHangup(context.Cause(m.ctx)) {
		return m.suspended
	}
	m.suspended = true
	m.appendEvent(events.Event{Type: events.RunInterrupted, Payload: events.RunInterruptedPayload{Reason: events.InterruptedHangup}})
	return true
}

// unlessSuspended records the start of something new, or nothing in a suspended
// run, and reports which. No such fact can follow run_interrupted.
func (m *runMachine) unlessSuspended(record func()) bool {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if m.suspendOnHangup() {
		return false
	}
	record()
	return true
}

// stopNode ends a node that the stop of the run, or a failed sibling, kept from
// finishing. It is the only way a started node becomes cancelled while the run
// executes. A suspended run records no end, so a resume finds the node
// uncertain; if the run fails instead, endAfterBatch cancels it.
func (m *runMachine) stopNode(id string) {
	if !m.suspending() {
		m.transitionNode(id, run.NodeCancelled)
	}
}

// wasStopped reports whether the stop of the run, not the node, is why its work
// ended with an error. In a suspended run a node with a finding of its own has
// failed, although its attempt was stopped as well.
func (m *runMachine) wasStopped(ctx context.Context, work completedNode) bool {
	return ctx.Err() != nil && isCancellation(work.err) && !m.failedByFinding(ctx, work)
}

// failedByFinding reports whether work failed by a finding of its own in a
// suspended run. No other reason to stop has this exception.
func (m *runMachine) failedByFinding(ctx context.Context, work completedNode) bool {
	return ctx.Err() != nil && work.hasFinding() && m.suspending()
}

// hasFinding reports that the policy blocked the node, a secret in its workspace
// included, or that the Git guard saw its agent change Git control files. The
// error may be joined with others, for example that of the stop.
func (work completedNode) hasFinding() bool {
	var changed *run.GitControlChange
	return work.blocked != nil || errors.As(work.err, &changed)
}

func isCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// asStopped is work as the stop of the run explains it. An executor that a
// stopped run abandoned is a stopped node, not a shutdown failure: the
// abandonment is only a diagnostic (ADR-0028). In a suspended run every node that
// was cut short is a stopped node.
func (m *runMachine) asStopped(ctx context.Context, work completedNode) completedNode {
	if ctx.Err() == nil {
		return work
	}
	suspended := m.suspending() // recorded before any fact about how the node ended
	if !work.shutdown && (!suspended || !work.cutShort()) {
		return work
	}
	work.err, work.shutdown = ctx.Err(), false
	work.unverified = work.unverified || work.unscanned
	return work
}

// cutShort reports that a stop, not the node, explains how the work ended: its
// call failed while it was being stopped, whatever the error says (an agent CLI
// reports an error of its own, a stop can fail, ADR-0091 decision 4), or it
// succeeded but its workspace was never scanned. A failure from before the stop
// and a finding are the node's own.
func (work completedNode) cutShort() bool {
	return !work.hasFinding() && (work.interrupted || work.unscanned && work.err == nil)
}

// endSuspended ends the scheduler without ending the run: nothing that is
// unfinished is reported, released or removed.
func (m *runMachine) endSuspended() {
	m.result.State, m.result.Outputs = run.RunInterrupted, nil
	m.close()
}

// close ends the machine of a run that stays open: no later cancel records
// anything, and live delivery has ended when it returns.
func (m *runMachine) close() {
	m.cancelMu.Lock()
	m.runEnded = true
	m.cancelMu.Unlock()
	m.emitter.Stop()
}
