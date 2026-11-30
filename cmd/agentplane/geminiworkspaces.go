package main

import (
	"context"

	"agentplane/internal/agent/gemini"
)

// geminiWorkspaces backs the Gemini CLI adapter's Git evidence port with
// internal/gitstate. It reuses the Claude Code implementation (canonical
// workspace, shared Git guard, path confinement) and only adapts the Begin
// return type to this adapter's own port, so no adapter imports another (R2, R7).
type geminiWorkspaces struct{ claudeWorkspaces }

// Begin records the Git baseline of root through the shared Claude Code
// implementation and returns it as the Gemini adapter's own Observation port.
func (w geminiWorkspaces) Begin(ctx context.Context, root string) (gemini.Observation, error) {
	observation, err := w.claudeWorkspaces.Begin(ctx, root)
	if err != nil {
		return nil, err
	}
	return observation, nil
}

// newGeminiAdapter builds the installed Gemini CLI adapter for binary, with
// guard as its Git control-file guard and the real user home. A nil guard
// fails closed through the embedded claudeWorkspaces.GitGuard.
func newGeminiAdapter(binary string, guard gitGuardFactory) gemini.Adapter {
	return gemini.Adapter{Binary: binary, Workspaces: geminiWorkspaces{claudeWorkspaces{guard: guard}}, UserHome: realUserHome()}
}
