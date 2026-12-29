package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Errors returned by CancelHandle.RequestUserCancel.
var (
	// ErrCancelNotRecorded means the cancel_requested fact could not be made
	// durable, so the run was not cancelled by this request (ADR-0079 decision 3).
	ErrCancelNotRecorded = errors.New("the cancel request could not be recorded")
	// ErrRunNotAttached means no run has started with this handle.
	ErrRunNotAttached = errors.New("no run is attached to this cancel handle")
)

// CancelStatus says what a user cancel request found.
type CancelStatus string

// Closed CancelStatus values.
const (
	// CancelRecorded: this request recorded cancel_requested and cancelled the run.
	CancelRecorded CancelStatus = "recorded"
	// CancelAlreadyRequested: a run-scoped cancel was already recorded; the
	// outcome carries the reason recorded first and nothing new was written.
	CancelAlreadyRequested CancelStatus = "already_requested"
	// CancelRunEnded: the run had already reached run_finished, or a hangup
	// suspended it (ADR-0091); nothing changed.
	CancelRunEnded CancelStatus = "run_ended"
)

// CancelOutcome is the answer to a user cancel request. Reason is the
// run-scoped cancel reason recorded first; it is empty for CancelRunEnded.
type CancelOutcome struct {
	Status CancelStatus
	Reason run.CancelReason
}

// CancelHandle lets a caller outside the scheduler stop one live run with the
// cause user_cancel from the source api (ADR-0079). Create it with
// NewCancelHandle and pass it in Options.CancelHandle; Run attaches the run
// before run_started is emitted, so a caller that learned of the run from its
// events always finds it attached. A handle serves one run.
type CancelHandle struct {
	mu      sync.Mutex
	machine *runMachine
}

// NewCancelHandle returns a handle with no run attached.
func NewCancelHandle() *CancelHandle { return &CancelHandle{} }

func (h *CancelHandle) attach(m *runMachine) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.machine = m
}

// RequestUserCancel records cancel_requested{scope: run, reason: user_cancel,
// source: api} through the run's persisting emitter and only then cancels the
// run with the typed cause user_cancel (F3.4 D6). It is idempotent: a repeat,
// or a request after another cause was recorded, writes nothing and reports the
// reason recorded first; a request after run_finished, or in a run that a hangup
// suspended, reports CancelRunEnded.
// When the fact cannot be persisted it returns ErrCancelNotRecorded and cancels
// nothing; once the run's log has failed every request, a repeat included,
// returns it, because no outcome of the run can be recorded any more. The
// unpersisted fact stays in the in-memory result, which the Options.Persist
// contract already marks not durable. It never waits for the run to stop. A
// nil handle has no run.
func (h *CancelHandle) RequestUserCancel() (CancelOutcome, error) {
	if h == nil {
		return CancelOutcome{}, ErrRunNotAttached
	}
	h.mu.Lock()
	m := h.machine
	h.mu.Unlock()
	if m == nil {
		return CancelOutcome{}, ErrRunNotAttached
	}
	return m.requestUserCancel()
}

// runDeadline is the time the run may still take; zero means no limit.
type runDeadline time.Duration

// authoredDeadline is the limit of a new run.
func authoredDeadline(definition *graph.Definition, options Options) runDeadline {
	limit, limited := options.TimeLimits.runTimeout(definition)
	if !limited {
		return 0
	}
	return runDeadline(limit)
}

// runContext derives the run context that a run deadline or a cancel handle
// cancels with a typed cause. Without either the caller's context is used
// unchanged and the returned cancel does nothing.
func runContext(ctx context.Context, limit runDeadline, handle *CancelHandle) (context.Context, context.CancelCauseFunc) {
	if limit == 0 && handle == nil {
		return ctx, func(error) {}
	}
	return context.WithCancelCause(ctx)
}

// arm starts the run deadline (F3.4), which cancels the run with the typed cause
// run_timeout. It starts after run_started or run_resumed so it measures the
// run, not preflight. The returned stop releases the timer.
func (limit runDeadline) arm(cancelRun context.CancelCauseFunc) func() {
	if limit == 0 {
		return func() {}
	}
	timer := time.AfterFunc(time.Duration(limit), func() {
		cancelRun(run.CancelCause{Reason: run.CancelRunTimeout})
	})
	return func() { timer.Stop() }
}

// requestUserCancel is RequestUserCancel under the run's cancel lock, which
// orders it against the cancel_requested of every other cause and against
// run_finished.
func (m *runMachine) requestUserCancel() (CancelOutcome, error) {
	m.cancelMu.Lock()
	defer m.cancelMu.Unlock()
	if m.runEnded || m.suspendOnHangup() {
		return CancelOutcome{Status: CancelRunEnded}, nil
	}
	// A run whose log already failed can record nothing, not even a repeat.
	if m.emitter.PersistError() != nil {
		return CancelOutcome{}, ErrCancelNotRecorded
	}
	if m.cancelSent {
		return CancelOutcome{Status: CancelAlreadyRequested, Reason: m.cancelReason}, nil
	}
	if reason := m.causeReason(); reason != "" {
		// Another cause won the race but its fact is not out yet: record it now
		// (first cause wins, F3.4 precedence rule 3). A fact that could not be
		// persisted is not claimed.
		m.emitRunCancel(reason)
		if m.emitter.PersistError() != nil {
			return CancelOutcome{}, ErrCancelNotRecorded
		}
		return CancelOutcome{Status: CancelAlreadyRequested, Reason: reason}, nil
	}
	// A run stopped without a typed cause (serve stops it that way when its log
	// cannot be written) cannot be cancelled by this request.
	if m.ctx.Err() != nil {
		return CancelOutcome{}, ErrCancelNotRecorded
	}
	m.emitRunCancel(run.CancelUserCancel)
	if m.emitter.PersistError() != nil {
		return CancelOutcome{}, ErrCancelNotRecorded
	}
	m.cancelRun(run.CancelCause{Reason: run.CancelUserCancel})
	return CancelOutcome{Status: CancelRecorded, Reason: run.CancelUserCancel}, nil
}
