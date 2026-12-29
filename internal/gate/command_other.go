//go:build !darwin && !linux && !windows

package gate

import (
	"context"
	"errors"
	"os"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// compareFiles fails closed: no supported way to compare the operands here.
func (Executor) compareFiles(context.Context, config, *os.File, *os.File, rt.ExecutionObservation) (events.GateEvidence, error) {
	return events.GateEvidence{}, errors.New("read-only diff unsupported on this platform")
}
