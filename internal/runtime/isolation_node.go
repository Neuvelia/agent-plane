package runtime

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// isolatedGateKeys are the embedded Gate configuration keys that name a
// directory of the source repository.
func isolatedGateKeys() []string { return []string{"workspace", "cwd"} }

// nodePlacement holds the repository-relative directories preflight resolved
// for one isolated node: the one its producer works in, under the config key
// that names it, and those its embedded Gate names.
type nodePlacement struct {
	key      string
	producer string
	gate     map[string]string
}

// apply returns the node a worker executes: the same definition with every
// directory moved to the same place inside the worktree at path, so a Gate cwd
// of <root>/service runs in <path>/service. The graph and its semantic version
// are never modified, and command and args are never rewritten.
func (p nodePlacement) apply(n graph.NodeDefinition, path string) graph.NodeDefinition {
	n.Config = cloneConfig(n.Config)
	n.Config[p.key] = filepath.Join(path, p.producer)
	if n.Loop == nil {
		return n // a node that only reads a view (view.go)
	}
	loop := *n.Loop
	loop.Gate.Config = cloneConfig(loop.Gate.Config)
	for key, relative := range p.gate {
		loop.Gate.Config[key] = filepath.Join(path, relative)
	}
	n.Loop = &loop
	return n
}

// placeNodes resolves the directories of every isolated node.
func placeNodes(ctx context.Context, d *graph.Definition, ids []string, plan isolationPlan) (map[string]nodePlacement, error) {
	placements := make(map[string]nodePlacement, len(ids))
	for _, id := range ids {
		placement, err := placeProducer(ctx, d.Nodes[id], plan)
		if err == nil {
			placement.gate, err = placeGate(ctx, d.Nodes[id].Loop.Gate, plan)
		}
		if err != nil {
			return nil, placementFailure(d, id, "", err)
		}
		placements[id] = placement
	}
	return placements, nil
}

// placeProducer places an Agent at the worktree root, because its workspace is
// the root of the source repository, and a Shell in its cwd.
func placeProducer(ctx context.Context, n graph.NodeDefinition, plan isolationPlan) (nodePlacement, error) {
	if n.Type != nodeTypeShell {
		return nodePlacement{key: "workspace", producer: "."}, nil
	}
	cwd, _ := n.Config["cwd"].(string)
	relative, err := plan.directory(ctx, "config.cwd", cwd)
	return nodePlacement{key: "cwd", producer: relative}, err
}

// placeGate resolves the directories an embedded Gate names. A directory
// reached through a tracked symlink to the source checkout would otherwise
// check the source instead of the isolated candidate (#404).
func placeGate(ctx context.Context, gate graph.LoopGateDefinition, plan isolationPlan) (map[string]string, error) {
	placed := map[string]string{}
	for _, key := range isolatedGateKeys() {
		dir, ok := gate.Config[key].(string)
		if !ok {
			continue
		}
		relative, err := plan.directory(ctx, "loop.gate.config."+key, dir)
		if err != nil {
			return nil, err
		}
		placed[key] = relative
	}
	return placed, nil
}

// directory maps dir, the value of the named config key, to its path relative
// to the source root.
func (p isolationPlan) directory(ctx context.Context, key, dir string) (string, error) {
	directories, ok := p.manager.(WorkspaceDirectories)
	if !ok {
		return "", fmt.Errorf("%s cannot be mapped into an isolated worktree: the configured workspace manager cannot map directories", key)
	}
	relative, err := directories.Directory(ctx, p.source, dir)
	if err != nil {
		return "", fmt.Errorf("%s cannot be mapped into an isolated worktree: %w", key, err)
	}
	return relative, nil
}

func cloneConfig(config graph.NodeConfig) graph.NodeConfig {
	copied := make(graph.NodeConfig, len(config)+1)
	for key, value := range config {
		copied[key] = cloneConfigValue(value)
	}
	return copied
}

func cloneConfigValue(value any) any {
	switch v := value.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		copied := make([]any, len(v))
		for i, item := range v {
			copied[i] = cloneConfigValue(item)
		}
		return copied
	case map[string]any:
		copied := make(map[string]any, len(v))
		for key, item := range v {
			copied[key] = cloneConfigValue(item)
		}
		return copied
	}
	return value
}

// NodeWorkspaces is an optional part of a WorkspaceManager whose Create and
// Integrate work depends on the node they are for, such as the record of the
// Git processes they start (ADR-0083). Snapshot and Remove get a Workspace,
// which belongs to one node.
type NodeWorkspaces interface {
	ForNode(nodeID string) WorkspaceManager
}

// managerFor is the manager of the calls made for the node id.
func (p isolationPlan) managerFor(id string) WorkspaceManager {
	if scoped, ok := p.manager.(NodeWorkspaces); ok {
		return scoped.ForNode(id)
	}
	return p.manager
}
