package main

import (
	"context"

	"agentplane/internal/agent"
	"agentplane/internal/agent/opencode"
)

// opencodeWorkspaces backs the OpenCode adapter's Git evidence port with
// internal/gitstate. It reuses the Claude Code implementation (canonical
// workspace, shared Git guard, path confinement) and only adapts the Begin
// return type to this adapter's own port, so no adapter imports another (R2, R7).
type opencodeWorkspaces struct{ claudeWorkspaces }

// Begin records the Git baseline of root through the shared Claude Code
// implementation and returns it as the OpenCode adapter's own Observation port.
func (w opencodeWorkspaces) Begin(ctx context.Context, root string) (opencode.Observation, error) {
	observation, err := w.claudeWorkspaces.Begin(ctx, root)
	if err != nil {
		return nil, err
	}
	return observation, nil
}

// newOpenCodeAdapter builds the installed OpenCode adapter for binary, a
// PROVIDER/MODEL name (empty for detection only, which needs no model), guard
// as its Git control-file guard and the real user home. A nil guard fails
// closed through the embedded claudeWorkspaces.GitGuard.
func newOpenCodeAdapter(binary, model string, guard gitGuardFactory) opencode.Adapter {
	return opencode.Adapter{Binary: binary, Model: model, Workspaces: opencodeWorkspaces{claudeWorkspaces{guard: guard}}, UserHome: realUserHome()}
}

// opencodeModelOption is the --opencode-model flag of `run` (ADR-0057 D2: one
// model per run, no graph schema change); its adapter's configuration walk
// stops at boundary as in adaptersWithin.
func opencodeModelOption(boundary string) *adapterOption {
	return &adapterOption{
		flag:        "opencode-model",
		placeholder: "PROVIDER/MODEL",
		validate:    opencode.ValidateModel,
		build: func(binary, model string, guard gitGuardFactory) agent.AgentAdapter {
			return newOpenCodeAdapter(binary, model, guard).WithConfigBoundary(boundary)
		},
	}
}
