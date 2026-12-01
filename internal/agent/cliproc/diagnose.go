package cliproc

import (
	"context"

	"agentplane/internal/agent"
)

// RunDiagnosed runs spec like Run and maps a classified failure through the
// adapter's fail with Error.Diagnostic(cli), copying the termination record
// onto the *agent.ExecutionError fail returns. fail builds the adapter's typed
// error from a code suffix ("start", "cancelled", ...), a safe message and the
// retained cause, adding the adapter's own code prefix. Any other error (the
// child's wait error) is returned unchanged for the adapter to classify.
func RunDiagnosed(ctx context.Context, spec Spec, cli string, fail func(code, message string, cause error) error) error {
	err := Run(ctx, spec)
	typed, ok := AsError(err)
	if !ok {
		return err
	}
	code, message := typed.Diagnostic(cli)
	out := fail(code, message, typed.Cause)
	if execErr, ok := out.(*agent.ExecutionError); ok && typed.Termination != nil { //nolint:errorlint // fail returns this exact type
		outcome := *typed.Termination
		execErr.Termination = &outcome
	}
	return out
}
