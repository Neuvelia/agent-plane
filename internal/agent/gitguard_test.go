package agent

import (
	"errors"
	"fmt"
	"testing"
)

type shapedGuardError struct{ cause error }

func (shapedGuardError) Error() string        { return "guard" }
func (shapedGuardError) GuardMessage() string { return "safe message" }
func (e shapedGuardError) Unwrap() error      { return e.cause }

func TestGuardFailureReadsTheSafeMessageAndCause(t *testing.T) {
	cause := errors.New("inner")
	message, got := GuardFailure(shapedGuardError{cause: cause})
	if message != "safe message" || !errors.Is(got, cause) {
		t.Fatalf("message=%q cause=%v", message, got)
	}
	wrapped := fmt.Errorf("outer: %w", errors.Join(errors.New("other"), shapedGuardError{cause: cause}))
	if message, got = GuardFailure(wrapped); message != "safe message" || !errors.Is(got, cause) || errors.Is(got, wrapped) {
		t.Fatalf("wrapped: message=%q cause=%v", message, got)
	}
	plain := errors.New("raw detail")
	message, got = GuardFailure(plain)
	if message != "Git files could not be checked" || !errors.Is(got, plain) {
		t.Fatalf("message=%q cause=%v", message, got)
	}
}
