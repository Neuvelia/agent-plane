//go:build darwin || linux

package cliproc_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// failCall is what a fake fail function was called with.
type failCall struct {
	code, message string
	cause         error
}

// recordingFail returns a fail function shaped like an adapter's: it wraps the
// diagnostic in an *agent.ExecutionError with a "fake_" prefix and records the
// call.
func recordingFail(calls *[]failCall) cliproc.Fail {
	return func(code, message string, cause error) error {
		*calls = append(*calls, failCall{code: code, message: message, cause: cause})
		return &agent.ExecutionError{AdapterID: "fake", Kind: agent.ErrorKind("fake_" + code), Cause: cause}
	}
}

func TestRunDiagnosedMapsAStartFailureThroughFail(t *testing.T) {
	var calls []failCall
	err := cliproc.RunDiagnosed(context.Background(), cliproc.Spec{Binary: "/nonexistent/binary", Env: []string{}}, "Fake", recordingFail(&calls))
	var execErr *agent.ExecutionError
	if !errors.As(err, &execErr) || execErr.Kind != "fake_start" {
		t.Fatalf("error=%v", err)
	}
	if len(calls) != 1 || calls[0].code != "start" || calls[0].message != "cannot start Fake CLI" || calls[0].cause == nil {
		t.Fatalf("calls=%+v", calls)
	}
	if execErr.Termination != nil {
		t.Fatalf("a start failure has no termination record: %v", execErr.Termination)
	}
}

func TestRunDiagnosedReturnsAnExitFailureUnmapped(t *testing.T) {
	var calls []failCall
	err := cliproc.RunDiagnosed(context.Background(), cliproc.Spec{Binary: "/bin/sh", Args: []string{"-c", "exit 3"}, Env: []string{}}, "Fake", recordingFail(&calls))
	var execErr *agent.ExecutionError
	if err == nil || errors.As(err, &execErr) || len(calls) != 0 {
		t.Fatalf("error=%v calls=%+v", err, calls)
	}
}

func TestRunDiagnosedCopiesTheTerminationRecordOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel only once the child announced itself, so the failure is the
	// classified cancelled stage rather than a context error before Start.
	var once sync.Once
	stdout := writerFunc(func(p []byte) (int, error) {
		once.Do(cancel)
		return len(p), nil
	})
	var calls []failCall
	spec := cliproc.Spec{Binary: "/bin/sh", Args: []string{"-c", "echo started; /bin/sleep 30 & wait"}, Env: []string{}, Stdout: stdout, Policy: proctree.Policy{Grace: 200 * time.Millisecond}}
	err := cliproc.RunDiagnosed(ctx, spec, "Fake", recordingFail(&calls))
	var execErr *agent.ExecutionError
	if !errors.As(err, &execErr) || execErr.Kind != "fake_cancelled" || !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	if len(calls) != 1 || calls[0].message != "execution cancelled" {
		t.Fatalf("calls=%+v", calls)
	}
	if execErr.Termination == nil {
		t.Fatal("termination record was not copied")
	}
}
