package main

import (
	"context"

	"agentplane/internal/agent/copilot"
)

// copilotWorkspaces backs the Copilot CLI adapter's Git evidence port with
// internal/gitstate. It reuses the Claude Code implementation (canonical
// workspace, shared Git guard, path confinement) and only adapts the Begin
// return type to this adapter's own port, so no adapter imports another (R2, R7).
type copilotWorkspaces struct{ claudeWorkspaces }

// Begin records the Git baseline through the Claude Code implementation and
// returns it as this adapter's Observation.
func (w copilotWorkspaces) Begin(ctx context.Context, root string) (copilot.Observation, error) {
	observation, err := w.claudeWorkspaces.Begin(ctx, root)
	if err != nil {
		return nil, err
	}
	return observation, nil
}

// newCopilotAdapter builds the installed Copilot CLI adapter for binary, with
// guard as its Git control-file guard and the real user home. A nil guard
// fails closed through the embedded claudeWorkspaces.GitGuard.
func newCopilotAdapter(binary string, guard gitGuardFactory) copilot.Adapter {
	return copilot.Adapter{Binary: binary, Workspaces: copilotWorkspaces{claudeWorkspaces{guard: guard}}, UserHome: realUserHome()}
}
