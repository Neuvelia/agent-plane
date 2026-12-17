package main

import (
	"context"
	"net/http"
	"path/filepath"

	"agentplane/internal/api"
	"agentplane/internal/domain/graph"
	"agentplane/internal/gitstate"
)

const (
	workspaceNotRegisteredCode = "workspace_not_registered"
	workspaceNotRegisteredText = "an Agent node's workspace is not a registered repository; add the folder in Settings, Repositories, or choose a listed repository on New run"
)

// registeredRoots returns the canonical repository roots the sidecar holds
// (ADR-0063), read once per start and never cached between starts.
type registeredRoots func() map[string]struct{}

// beginAgentStart runs the ADR-0060 decision 4 checks in order and then marks
// the start as begun; 4.1, 4.3 and 4.4 join here.
func beginAgentStart(ctx context.Context, def *graph.Definition, held registeredRoots) error {
	if err := refuseUnregisteredWorkspaces(ctx, def, held); err != nil {
		return err
	}
	return api.BeginRun(ctx) // the client left: create nothing
}

// refuseUnregisteredWorkspaces is ADR-0060 decision 4.2: every Agent node's
// workspace, canonicalised as the Agent contract does, must equal a registered
// root, whatever the node's isolation. It runs before any run exists, so a
// refusal leaves no directory, event or store record. The error names nodes,
// never paths. The ADR-0060 checks 4.1, 4.3 and 4.4 belong before and after
// this call in the starter.
func refuseUnregisteredWorkspaces(ctx context.Context, def *graph.Definition, held registeredRoots) error {
	agents := agentNodeIDs(def)
	if len(agents) == 0 {
		return nil
	}
	var roots map[string]struct{}
	if held != nil {
		roots = held()
	}
	var refused []string
	checked := map[string]bool{} // workspace spelling -> registered
	for _, id := range agents {
		workspace, _ := def.Nodes[id].Config["workspace"].(string)
		ok, seen := checked[workspace]
		if !seen {
			var err error
			if ok, err = workspaceRegistered(ctx, workspace, roots); err != nil {
				return err
			}
			checked[workspace] = ok
		}
		if !ok {
			refused = append(refused, id)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return &api.StartError{Status: http.StatusUnprocessableEntity, Code: workspaceNotRegisteredCode, Message: workspaceNotRegisteredText, Nodes: refused}
}

// workspaceRegistered canonicalises workspace and looks it up in roots. Any
// refusal of the folder (missing, not a Git root, no commit) means it is not
// registered; only a cancelled context is returned as an error.
func workspaceRegistered(ctx context.Context, workspace string, roots map[string]struct{}) (bool, error) {
	if len(roots) == 0 || !filepath.IsAbs(workspace) {
		return false, ctx.Err()
	}
	// CanonicalWorkspace returns the symlink-resolved path on success, so a
	// folder whose resolved path is no registered root can never match: no Git
	// runs in an unregistered folder.
	resolved, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return false, ctx.Err()
	}
	if _, ok := roots[resolved]; !ok {
		return false, ctx.Err()
	}
	root, err := gitstate.CanonicalWorkspace(ctx, workspace)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	if err != nil {
		return false, nil
	}
	_, ok := roots[root]
	return ok, nil
}

// agentNodeIDs returns the sorted ids of the Agent nodes.
func agentNodeIDs(def *graph.Definition) []string {
	var ids []string
	for _, id := range sortedNodeIDs(def) {
		if def.Nodes[id].Type == "agent" {
			ids = append(ids, id)
		}
	}
	return ids
}
