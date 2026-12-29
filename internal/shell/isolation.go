package shell

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Values of the Shell config.isolation key (F3.1c, ADR-0041). The runtime
// decides which nodes may use a worktree and moves cwd into it; the executor
// only runs in the cwd it is given.
const (
	isolationNone     = "none"
	isolationWorktree = "worktree"
)

// RequestsWorktreeIsolation reports whether a Shell node asks for its own
// linked worktree.
func RequestsWorktreeIsolation(node graph.NodeDefinition) bool {
	return node.Type == "shell" && node.Config["isolation"] == isolationWorktree
}

func validateIsolation(config graph.NodeConfig) error {
	raw, present := config["isolation"]
	if !present || raw == isolationNone || raw == isolationWorktree {
		return nil
	}
	return errors.New(`isolation must be "none" or "worktree"`)
}
