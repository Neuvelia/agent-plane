package main

import (
	"context"

	"agentplane/internal/agent/claudecode"
	"agentplane/internal/gitstate"
)

// claudeWorkspaces backs the Claude Code adapter's Git evidence port with
// internal/gitstate. It lives in the composition root so the adapter imports no
// other adapter (R2, R7).
type claudeWorkspaces struct{}

func (claudeWorkspaces) Canonical(ctx context.Context, workspace string) (string, error) {
	return gitstate.CanonicalWorkspace(ctx, workspace)
}

func (claudeWorkspaces) Begin(ctx context.Context, root string) (claudecode.Observation, error) {
	before, err := gitstate.SnapshotNow(ctx, root)
	if err != nil {
		return nil, err
	}
	ignored, err := gitstate.IgnoredInventory(ctx, root)
	if err != nil {
		return nil, err
	}
	return claudeObservation{root: root, before: before, ignored: ignored}, nil
}

// GitControl maps gitstate's control locations onto the adapter's port type.
func (claudeWorkspaces) GitControl(ctx context.Context, root string) (claudecode.GitControl, error) {
	paths, err := gitstate.GitControlPaths(ctx, root)
	if err != nil {
		return claudecode.GitControl{}, err
	}
	return claudecode.GitControl{Dirs: paths.Dirs, Hooks: paths.Hooks, Files: paths.Files}, nil
}

func (claudeWorkspaces) Confined(root, rel string) bool {
	_, err := gitstate.ConfinedPath(root, rel)
	return err == nil
}

type claudeObservation struct {
	root    string
	before  gitstate.Snapshot
	ignored map[string]bool
}

func (o claudeObservation) Changed(ctx context.Context) ([]string, error) {
	after, err := gitstate.SnapshotAfter(ctx, o.root, o.before, o.ignored)
	if err != nil {
		return nil, err
	}
	return gitstate.ChangedSnapshots(o.before, after), nil
}

// newClaudeAdapter builds the installed Claude Code adapter for binary.
func newClaudeAdapter(binary string) claudecode.Adapter {
	return claudecode.Adapter{Binary: binary, Workspaces: claudeWorkspaces{}}
}
