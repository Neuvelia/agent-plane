package main

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// A refusal that names no path is left as it is: no secret is read for it, and
// nothing says that file names are hidden.
func TestPlannerFailureLeavesARefusalWithoutPathsAlone(t *testing.T) {
	refusal := &resume.Refusal{Code: resume.CodeUncertainNodes, Detail: `node "a" started`}
	var got *resume.Refusal
	err := (loadedResume{}).plannerFailure(context.Background(), refusal, nil)
	if !errors.As(err, &got) || got != refusal {
		t.Fatalf("got %v", err)
	}
}
