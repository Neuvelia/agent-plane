package cursor

import (
	"context"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
)

// runProcess runs the Cursor CLI (cliproc appends "CLI" to its messages) through cliproc and maps its classified
// failures to cursor_* diagnostics. The tree is always owned through
// proctree; stderr is discarded by cliproc and never surfaces.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	err := cliproc.Run(ctx, spec)
	typed, ok := cliproc.AsError(err)
	if !ok {
		return err
	}
	code, message := typed.Diagnostic("Cursor")
	out := fail(code, message, typed.Cause)
	if execErr, ok := out.(*agent.ExecutionError); ok && typed.Termination != nil { //nolint:errorlint // fail returns this exact type
		outcome := *typed.Termination
		execErr.Termination = &outcome
	}
	return out
}
