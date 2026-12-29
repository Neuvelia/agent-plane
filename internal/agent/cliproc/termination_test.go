package cliproc_test

import (
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

func TestWithTerminationCopiesTheRecordOfTheRunError(t *testing.T) {
	outcome := proctree.Outcome{Leaked: 2}
	runErr := &agent.ExecutionError{Kind: "test_cancelled", Termination: &outcome}
	err := &agent.ExecutionError{Kind: "test_git"}
	if got := cliproc.WithTermination(err, runErr); !errors.Is(got, err) || err.Termination == nil || err.Termination.Leaked != 2 || err.Termination == &outcome {
		t.Fatalf("got=%v termination=%+v", got, err.Termination)
	}
}

func TestWithTerminationKeepsAnExistingRecordAndIgnoresOtherErrors(t *testing.T) {
	own := proctree.Outcome{Leaked: 1}
	err := &agent.ExecutionError{Kind: "test_git", Termination: &own}
	cliproc.WithTermination(err, &agent.ExecutionError{Termination: &proctree.Outcome{Leaked: 5}})
	if err.Termination != &own {
		t.Fatalf("existing record replaced: %+v", err.Termination)
	}
	plain := &agent.ExecutionError{Kind: "test_git"}
	cliproc.WithTermination(plain, errors.New("exit status 1"))
	if plain.Termination != nil {
		t.Fatalf("record from a plain error: %+v", plain.Termination)
	}
}
