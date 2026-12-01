package main

import (
	"context"

	"agentplane/internal/agent/cursor"
)

// cursorWorkspaces backs the Cursor CLI adapter's Git evidence port with
// internal/gitstate. It reuses the Claude Code implementation (canonical
// workspace, shared Git guard, path confinement) and only adapts the Begin
// return type to this adapter's own port, so no adapter imports another (R2, R7).
type cursorWorkspaces struct{ claudeWorkspaces }

func (w cursorWorkspaces) Begin(ctx context.Context, root string) (cursor.Observation, error) {
	observation, err := w.claudeWorkspaces.Begin(ctx, root)
	if err != nil {
		return nil, err
	}
	return observation, nil
}

// newCursorAdapter builds the installed Cursor CLI adapter for binary, with
// guard as its Git control-file guard and the real user home. A nil guard
// fails closed through the embedded claudeWorkspaces.GitGuard.
func newCursorAdapter(binary string, guard gitGuardFactory) cursor.Adapter {
	return cursor.Adapter{Binary: binary, Workspaces: cursorWorkspaces{claudeWorkspaces{guard: guard}}, UserHome: realUserHome()}
}
