package main

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// gitEvidence backs the Git evidence port every CLI adapter shares
// (cliproc.Workspaces) with internal/gitstate. It lives in the composition root
// so no adapter imports the Git adapter or another adapter (R2, R7). It is not
// gitWorkspaces, the F3.1 worktree manager.
type gitEvidence struct {
	guard gitGuardFactory
}

func (gitEvidence) Canonical(ctx context.Context, workspace string) (string, error) {
	return gitstate.CanonicalWorkspace(ctx, workspace)
}

func (gitEvidence) Begin(ctx context.Context, root string) (cliproc.Observation, error) {
	before, err := gitstate.SnapshotNow(ctx, root)
	if err != nil {
		return nil, err
	}
	ignored, err := gitstate.IgnoredInventory(ctx, root)
	if err != nil {
		return nil, err
	}
	return gitObservation{root: root, before: before, ignored: ignored}, nil
}

// GitGuard builds the shared Git guard the adapter table handed in. A nil
// guard fails closed: the adapter reports <prefix>_git and never starts.
func (w gitEvidence) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	if w.guard == nil {
		return nil, errNoGitGuard
	}
	return w.guard(ctx, root)
}

var errNoGitGuard = errors.New("no Git guard was composed for this adapter")

func (gitEvidence) Confined(root, rel string) bool {
	_, err := gitstate.ConfinedPath(root, rel)
	return err == nil
}

type gitObservation struct {
	root    string
	before  gitstate.Snapshot
	ignored map[string]bool
}

func (o gitObservation) Changed(ctx context.Context) ([]string, error) {
	after, err := gitstate.SnapshotAfter(ctx, o.root, o.before, o.ignored)
	if err != nil {
		return nil, err
	}
	return gitstate.ChangedSnapshots(o.before, after), nil
}
