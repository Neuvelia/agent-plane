package agent

import (
	"context"
	"errors"
)

// GitGuard checks, once an agent process has ended, that the Git control files
// of its workspace (hooks, config, exclude rules, redirects) were not changed.
// Every adapter whose agent has file-write tools runs one around the child
// (ADR-0051). The implementation lives in internal/gitstate; the composition
// root hands it to the adapter, so no adapter imports another package.
type GitGuard interface {
	// Verify fails when a guarded Git file changed or Git now reads another
	// location. It must run even when ctx was cancelled.
	Verify(ctx context.Context) error
}

// GuardFailure returns the safe message of a guard failure and its cause, so an
// adapter can report it under its own diagnostic code (claude_git, ...). An
// error the guard did not shape gets a generic message and is kept as the cause.
func GuardFailure(err error) (message string, cause error) {
	var shaped interface {
		error
		GuardMessage() string
	}
	if errors.As(err, &shaped) {
		return shaped.GuardMessage(), errors.Unwrap(shaped)
	}
	return "Git files could not be checked", err
}
