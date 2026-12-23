//go:build !linux && !darwin

package proctree

import (
	"context"
	"errors"
	"fmt"
)

var errNoIdentityHere = fmt.Errorf("terminating a recorded process group on this platform: %w", errors.ErrUnsupported)

// TerminateRecorded signals nothing: this platform has no readable process
// identity, so no recorded group can be proven (ADR-0083 decision 8).
func TerminateRecorded(context.Context, Identity, Policy) (Outcome, error) {
	return Outcome{}, errNoIdentityHere
}
