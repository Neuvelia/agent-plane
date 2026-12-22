package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"agentplane/internal/domain/graph"
)

// WorkspaceDirectories is the optional capability of a WorkspaceManager that
// isolated Shell nodes need (F3.1c, ADR-0041): a Shell names a working
// directory, not a repository. A graph that isolates a Shell node fails
// preflight when the manager lacks it. Implementations only read, resolve
// symlinks before they compare paths, and return errors that are safe to show.
type WorkspaceDirectories interface {
	// Repository returns the canonical root of the Git worktree that contains
	// an absolute cwd, or the runner's working directory for any other cwd.
	Repository(ctx context.Context, cwd string) (string, error)
	// Directory resolves cwd (against source.Root when relative) and returns its
	// path relative to the root. It fails unless the directory is inside the
	// repository and part of the base commit, so it exists in every worktree.
	Directory(ctx context.Context, source WorkspaceSource, cwd string) (string, error)
}

// shellPlacement holds the repository-relative directories preflight resolved
// for one isolated Shell node: its cwd and those its embedded Gate names.
type shellPlacement struct {
	cwd  string
	gate map[string]string
}

// apply returns the node a worker executes: the same definition with every
// directory moved to the same place inside the worktree at path. The graph is
// never modified and command and args are never rewritten.
func (p shellPlacement) apply(n graph.NodeDefinition, path string) graph.NodeDefinition {
	n.Config = cloneConfig(n.Config)
	n.Config["cwd"] = filepath.Join(path, p.cwd)
	loop := *n.Loop
	loop.Gate.Config = cloneConfig(loop.Gate.Config)
	for key, relative := range p.gate {
		loop.Gate.Config[key] = filepath.Join(path, relative)
	}
	n.Loop = &loop
	return n
}

// effectiveNode points node id at its worktree.
func (p isolationPlan) effectiveNode(id string, n graph.NodeDefinition, path string) graph.NodeDefinition {
	if placement, ok := p.shells[id]; ok {
		return placement.apply(n, path)
	}
	return isolatedNode(n, p.source.Root, path)
}

// sourceWorkspace names the repository an isolated node starts from: the
// Agent's declared workspace, or the repository that holds the Shell's cwd.
func sourceWorkspace(ctx context.Context, n graph.NodeDefinition, manager WorkspaceManager) (string, error) {
	if n.Type != nodeTypeShell {
		workspace, _ := n.Config["workspace"].(string)
		return workspace, nil
	}
	directories, ok := manager.(WorkspaceDirectories)
	if !ok {
		return "", errors.New("the configured workspace manager cannot isolate Shell nodes")
	}
	cwd, _ := n.Config["cwd"].(string)
	return directories.Repository(ctx, cwd)
}

// placeShells resolves the directories of every isolated Shell node. The
// embedded Gate follows the same rule as the producer: a directory reached
// through a symlink to the source checkout would otherwise check the source
// instead of the isolated candidate.
func placeShells(ctx context.Context, d *graph.Definition, ids []string, plan isolationPlan) (map[string]shellPlacement, error) {
	placements := map[string]shellPlacement{}
	directories, _ := plan.manager.(WorkspaceDirectories)
	for _, id := range ids {
		n := d.Nodes[id]
		if n.Type != nodeTypeShell {
			continue
		}
		cwd, _ := n.Config["cwd"].(string)
		relative, err := directories.Directory(ctx, plan.source, cwd)
		if err != nil {
			return nil, isolationFailure(d, id, fmt.Sprintf("node %q: config.cwd cannot be mapped into an isolated worktree: %v", id, err))
		}
		placement := shellPlacement{cwd: relative, gate: map[string]string{}}
		for _, key := range isolatedGateKeys() {
			dir, ok := n.Loop.Gate.Config[key].(string)
			if !ok {
				continue
			}
			if placement.gate[key], err = directories.Directory(ctx, plan.source, dir); err != nil {
				return nil, isolationFailure(d, id, fmt.Sprintf("node %q: loop.gate.config.%s cannot be mapped into an isolated worktree: %v", id, key, err))
			}
		}
		placements[id] = placement
	}
	return placements, nil
}
