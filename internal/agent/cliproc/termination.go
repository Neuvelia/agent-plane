package cliproc

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// WithTermination copies the process-tree termination record of runErr onto
// err, so a failure found after the child ran (a changed Git control file, a
// planted workspace configuration) still reports to the trace how the tree was
// stopped (and whether processes leaked). err is
// returned unchanged when either error is not an *agent.ExecutionError or err
// already carries a record; otherwise its record is set in place and err is
// returned so the caller can return it directly.
func WithTermination(err, runErr error) error {
	var source, target *agent.ExecutionError
	if !errors.As(runErr, &source) || !errors.As(err, &target) || target.Termination != nil {
		return err
	}
	if outcome := source.ProcessTermination(); outcome != nil {
		copied := *outcome
		target.Termination = &copied
	}
	return err
}
