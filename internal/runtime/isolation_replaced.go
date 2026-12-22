package runtime

import (
	"context"
	"fmt"
)

// codeWorkspaceReplaced marks an isolated node whose directory was replaced
// while the node ran (#425). It is an operational failure, never a verdict.
const codeWorkspaceReplaced = "E_WORKSPACE_REPLACED"

// isolatedDirectories are the worktree and the mapped directories of one
// isolated node run. A worker gets its own copy; the zero value belongs to a
// node without isolation and has nothing to check.
type isolatedDirectories struct {
	id        string
	workspace Workspace
	placement nodePlacement
}

// directoriesOf reads coordinator-owned state, so only the coordinator calls it.
func (m *runMachine) directoriesOf(id string) isolatedDirectories {
	w := m.worktrees[id]
	if w == nil {
		return isolatedDirectories{}
	}
	return isolatedDirectories{id: id, workspace: w.handle, placement: m.isolation.placements[id]}
}

// check reports the first directory of the node that no longer leads to its
// place in the worktree. A producer or Gate that ran there could have put a
// symlink to the source checkout in its way, so this precedes every producer
// attempt, the Gate and the runtime's own Git commands in the worktree. A
// finished context is returned as it is, so the node ends as cancelled.
func (d isolatedDirectories) check(ctx context.Context) error {
	if d.workspace == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.checkKey("config."+d.placement.key, d.placement.producer); err != nil {
		return err
	}
	for _, key := range isolatedGateKeys() {
		relative, named := d.placement.gate[key]
		if !named {
			continue
		}
		if err := d.checkKey("loop.gate.config."+key, relative); err != nil {
			return err
		}
	}
	return nil
}

func (d isolatedDirectories) checkKey(key, relative string) error {
	err := d.workspace.CheckDirectory(relative)
	if err == nil {
		return nil
	}
	return &isolationError{code: codeWorkspaceReplaced, err: fmt.Errorf("node %q: %s no longer leads to its directory in the isolated worktree: %w", d.id, key, err)}
}

// checked returns the producer's result, failed when the producer succeeded
// but left a replaced directory behind.
func (d isolatedDirectories) checked(ctx context.Context, work completedNode) completedNode {
	if work.err == nil {
		work.err = d.check(ctx)
	}
	return work
}

// root is the worktree directory, or empty for a node without isolation.
func (d isolatedDirectories) root() string {
	if d.workspace == nil {
		return ""
	}
	return d.workspace.Path()
}

// checkRoot is check for work that uses only the worktree as a whole.
func (d isolatedDirectories) checkRoot() error {
	if d.workspace == nil {
		return nil
	}
	return d.workspace.CheckDirectory(".")
}
