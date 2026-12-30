package agent

import (
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

type ErrorKind string

const (
	ErrorUnavailable  ErrorKind = "unavailable"
	ErrorDetection    ErrorKind = "detection"
	ErrorInvalidInput ErrorKind = "invalid_input"
	ErrorStart        ErrorKind = "start"
	ErrorExecution    ErrorKind = "execution"
	ErrorUnsupported  ErrorKind = "unsupported_capability"
)

// ExecutionError retains a useful category and original cause without
// placing provider details in runtime lifecycle events.
type ExecutionError struct {
	NodeID    string
	AdapterID AdapterID
	Kind      ErrorKind
	Cause     error
	// Termination records how an adapter-owned process tree was stopped.
	Termination *proctree.Outcome
}

// ProcessTermination returns the tree termination record, looking through a
// wrapping ExecutionError, or nil.
func (e *ExecutionError) ProcessTermination() *proctree.Outcome {
	if e.Termination != nil {
		return e.Termination
	}
	var inner interface{ ProcessTermination() *proctree.Outcome }
	if errors.As(e.Cause, &inner) {
		return inner.ProcessTermination()
	}
	return nil
}

func (e *ExecutionError) Error() string {
	if e.Cause == nil {
		return fmt.Sprintf("agent node %q adapter %q: %s", e.NodeID, graph.ShownName(string(e.AdapterID)), e.Kind)
	}
	return fmt.Sprintf("agent node %q adapter %q: %s: %v", e.NodeID, graph.ShownName(string(e.AdapterID)), e.Kind, e.Cause)
}
func (e *ExecutionError) Unwrap() error { return e.Cause }

// DiagnosticCode exposes a finite safe vocabulary to generic event consumers.
// Unknown provider-supplied kinds cannot enter the trace as diagnostic text.
func (e *ExecutionError) DiagnosticCode() string {
	var diagnostic interface{ DiagnosticCode() string }
	if errors.As(e.Cause, &diagnostic) {
		return diagnostic.DiagnosticCode()
	}
	switch e.Kind {
	case ErrorUnavailable, ErrorDetection, ErrorInvalidInput, ErrorStart, ErrorExecution, ErrorUnsupported:
		return "agent_" + string(e.Kind)
	default:
		return "agent_execution"
	}
}
