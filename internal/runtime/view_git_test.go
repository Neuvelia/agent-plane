package runtime_test

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

func (*gitWorkspaces) ViewRef(runID, nodeID string) (string, error) {
	return worktree.ViewRef(runID, nodeID)
}

func (g *gitWorkspaces) BuildView(ctx context.Context, s runtime.WorkspaceSource, ref string, units []runtime.ViewUnit) (runtime.WorkspaceView, error) {
	inputs := make([]worktree.ViewUnit, len(units))
	for i, unit := range units {
		inputs[i] = worktree.ViewUnit(unit)
	}
	result, err := g.mgr.BuildView(ctx, worktreeSource(s), ref, inputs)
	view := runtime.WorkspaceView{Commit: result.Commit}
	if c := result.Conflict; c != nil {
		view.Conflict = &runtime.ViewConflict{Unit: c.Unit, TipCommit: c.TipCommit, Paths: c.Paths, Omitted: c.Omitted}
	}
	return view, err
}
