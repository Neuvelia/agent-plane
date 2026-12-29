package permissions

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Where the effective request of one permission comes from (F3.9c). The report
// does not say it and its schema does not change, so it is answered beside it.
const (
	SourceNode         = "node"
	SourceGraphDefault = "graph_default"
	SourceNotDeclared  = "not_declared"
)

// Sources names, for every Shell and Agent node of a definition that Validate
// accepted, the source of each permission: node ID, then permission name.
func Sources(definition *graph.Definition) (map[string]map[string]string, error) {
	policy, err := graph.ReadGraphPolicy(definition.Policy)
	if err != nil {
		return nil, fmt.Errorf("read graph policy: %w", err)
	}
	sources := map[string]map[string]string{}
	for id, node := range definition.Nodes {
		if node.Type != nodeTypeShell && node.Type != nodeTypeAgent {
			continue
		}
		own := graph.Permissions{}
		if raw, present := node.Config["policy"]; present {
			if own, err = graph.ReadNodePolicy(raw); err != nil {
				return nil, fmt.Errorf("read policy of node %q: %w", id, err)
			}
		}
		sources[id] = nodeSources(own, policy.Defaults)
	}
	return sources, nil
}

// nodeSources follows graph.EffectivePermissions: a key the node declares
// replaces the graph default.
func nodeSources(own, defaults graph.Permissions) map[string]string {
	source := func(onNode, byDefault bool) string {
		switch {
		case onNode:
			return SourceNode
		case byDefault:
			return SourceGraphDefault
		}
		return SourceNotDeclared
	}
	return map[string]string{
		events.PolicyPermissionPathsWrite: source(own.WritePaths.Declared, defaults.WritePaths.Declared),
		events.PolicyPermissionNetwork:    source(own.Network != "", defaults.Network != ""),
		events.PolicyPermissionShell:      source(own.Shell != "", defaults.Shell != ""),
		events.PolicyPermissionCommands:   source(own.Commands.Declared, defaults.Commands.Declared),
	}
}
