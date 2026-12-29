package run

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// CancelReason is the closed vocabulary of why a run or node was stopped. It
// mirrors the reason carried by terminal events (ADR-0028).
type CancelReason string

// The five reasons, equal to the strings carried by terminal events.
const (
	CancelInterrupt     CancelReason = events.ReasonInterrupt
	CancelUserCancel    CancelReason = events.ReasonUserCancel
	CancelRunTimeout    CancelReason = events.ReasonRunTimeout
	CancelSiblingFailed CancelReason = events.ReasonSiblingFailed
	CancelNodeTimeout   CancelReason = events.ReasonNodeTimeout
)

// Valid reports whether r belongs to the closed vocabulary.
func (r CancelReason) Valid() bool { return events.ValidReason(string(r)) }

// CancelCause is the typed value passed to context.WithCancelCause. Node names
// the node a node-scoped cause belongs to; it is empty for run causes.
type CancelCause struct {
	Reason CancelReason
	Node   string
	// Hangup says that an interrupt was the loss of the runner's terminal or
	// session, which only suspends a run that can be resumed (ADR-0091).
	Hangup bool
}

func (c CancelCause) Error() string { return "cancelled: " + string(c.Reason) }

// ReasonOf reads a reason from a typed CancelCause anywhere in the error chain.
// Error text, context.Canceled and context.DeadlineExceeded never yield one.
func ReasonOf(cause error) (CancelReason, bool) {
	value, ok := causeOf(cause)
	if !ok || !value.Reason.Valid() {
		return "", false
	}
	return value.Reason, true
}

// IsHangup reports whether a typed CancelCause anywhere in the error chain is a
// hangup.
func IsHangup(cause error) bool {
	value, ok := causeOf(cause)
	return ok && value.Hangup
}

func causeOf(cause error) (CancelCause, bool) {
	var value CancelCause
	var pointer *CancelCause
	switch {
	case errors.As(cause, &value):
		return value, true
	case errors.As(cause, &pointer) && pointer != nil:
		return *pointer, true
	}
	return CancelCause{}, false
}
