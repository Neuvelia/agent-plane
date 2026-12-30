//go:build !linux

package main

import (
	"context"
	"testing"
)

// Only Linux can hold a check: elsewhere confinement: required is refused in
// preflight.
//
// roadmap: F3.9f-AC4
func TestConfinedCheckIsRefusedOnThisPlatform(t *testing.T) {
	answer, err := nodeExecutor{}.PreflightCheckConfinement(context.Background(), t.TempDir())
	if err == nil {
		t.Fatalf("answered %+v", answer)
	}
}
