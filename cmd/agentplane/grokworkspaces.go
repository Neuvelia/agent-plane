package main

import (
	"context"

	"agentplane/internal/agent/grok"
)

// grokWorkspaces backs the Grok Build adapter's Git evidence port with
// internal/gitstate. It reuses the Claude Code implementation (canonical
// workspace, shared Git guard, path confinement) and only adapts the Begin
// return type to this adapter's own port, so no adapter imports another (R2, R7).
type grokWorkspaces struct{ claudeWorkspaces }

// Begin takes the Git baseline through the Claude Code implementation.
func (w grokWorkspaces) Begin(ctx context.Context, root string) (grok.Observation, error) {
	observation, err := w.claudeWorkspaces.Begin(ctx, root)
	if err != nil {
		return nil, err
	}
	return observation, nil
}

// newGrokAdapter builds the installed Grok Build adapter for binary.
func newGrokAdapter(binary string) grok.Adapter {
	return grok.Adapter{Binary: binary, Workspaces: grokWorkspaces{}}
}
