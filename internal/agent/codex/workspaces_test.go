package codex

import (
	"context"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
	"agentplane/internal/gitstate"
)

// testWorkspaces supplies the Git guard that cmd/agentplane supplies in
// production. This adapter uses no other method of the port.
type testWorkspaces struct{ cliproc.Workspaces }

func (testWorkspaces) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	guard, err := gitstate.NewGuard(ctx, root, gitstate.GitControlPaths)
	if err != nil {
		return nil, err
	}
	return guard, nil
}
