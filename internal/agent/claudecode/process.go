package claudecode

import (
	"context"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
)

// runProcess runs the Claude Code CLI through cliproc and maps its classified
// failures to claude_* diagnostics. The tree is always owned through
// proctree; stderr is discarded by cliproc and never surfaces.
func runProcess(ctx context.Context, spec cliproc.Spec) error {
	err := cliproc.Run(ctx, spec)
	typed, ok := cliproc.AsError(err)
	if !ok {
		return err
	}
	code, message := typed.Diagnostic("Claude Code")
	out := fail(code, message, typed.Cause)
	if execErr, ok := out.(*agent.ExecutionError); ok && typed.Termination != nil { //nolint:errorlint // fail returns this exact type
		outcome := *typed.Termination
		execErr.Termination = &outcome
	}
	return out
}
