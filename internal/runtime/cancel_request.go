package runtime

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// causeReason reads the typed cancel cause of the run context. Error text and
// the bare context errors never yield a reason.
func (m *runMachine) causeReason() run.CancelReason {
	if m.ctx == nil || m.ctx.Err() == nil {
		return ""
	}
	reason, _ := run.ReasonOf(context.Cause(m.ctx))
	return reason
}

// runCancelReason is the reason of the cancelled run: the reason of the
// run-scoped cancel_requested when one was sent, else the context cause. They
// differ only when another cause cancelled the context while a user cancel's
// fact was being persisted; the recorded fact came first and wins (F3.4
// precedence rule 3), so the terminal facts agree with it. The caller must not
// hold cancelMu.
func (m *runMachine) runCancelReason() run.CancelReason {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if m.cancelSent {
		return m.cancelReason
	}
	return m.causeReason()
}

// cancelledNodeReason explains a cancelled node: the run's cancel reason, or a
// failed sibling when the run context is still live. It is empty when the run
// has no such cause (noCancelCause).
func (m *runMachine) cancelledNodeReason() run.CancelReason {
	if m.noCancelCause {
		return ""
	}
	if m.ctx != nil && m.ctx.Err() != nil {
		return m.runCancelReason()
	}
	return run.CancelSiblingFailed
}

// requestRunCancel emits the run-scoped cancel_requested fact once, before any
// process termination or terminal fact, and never after run_finished. A cancel
// without a typed cause (a bare context.Canceled) has no reason and emits nothing.
// A hangup of a resumable run is recorded as run_interrupted instead (suspend.go).
func (m *runMachine) requestRunCancel() {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if m.suspendOnHangup() || m.cancelSent || m.runEnded {
		return
	}
	if reason := m.causeReason(); reason != "" {
		m.emitRunCancel(reason)
	}
}

// emitRunCancel appends the run-scoped cancel_requested for reason and marks it
// sent. The caller holds cancelMu and has checked that none was sent and the
// run has not ended. The fact is marked sent even when persisting it failed, so
// the run never holds two.
func (m *runMachine) emitRunCancel(reason run.CancelReason) {
	m.cancelSent, m.cancelReason = true, reason
	source := events.CancelSourceSignal
	switch reason {
	case run.CancelRunTimeout, run.CancelNodeTimeout:
		source = events.CancelSourceDeadline
	case run.CancelUserCancel:
		source = events.CancelSourceAPI
	case run.CancelSiblingFailed:
		source = events.CancelSourceFailure
	}
	m.appendEvent(events.Event{Type: events.CancelRequested, Payload: events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: string(reason), Source: source}})
}
