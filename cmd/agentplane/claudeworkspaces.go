package main

import (
	"context"
	"errors"

	"agentplane/internal/agent"
	"agentplane/internal/agent/claudecode"
	"agentplane/internal/gitstate"
)

// claudeWorkspaces backs the Claude Code adapter's Git evidence port with
// internal/gitstate. It lives in the composition root so the adapter imports no
// other adapter (R2, R7).
type claudeWorkspaces struct {
	guard gitGuardFactory
}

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

// GitGuard builds the shared Git guard the adapter table handed in.
func (w claudeWorkspaces) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	if w.guard == nil {
		return nil, errNoGitGuard // fail closed: the adapter reports claude_git
	}
	return w.guard(ctx, root)
}

var errNoGitGuard = errors.New("no Git guard was composed for this adapter")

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

// newClaudeAdapter builds the installed Claude Code adapter for binary, with
// guard as its Git control-file guard.
func newClaudeAdapter(binary string, guard gitGuardFactory) claudecode.Adapter {
	return claudecode.Adapter{Binary: binary, Workspaces: claudeWorkspaces{guard: guard}}
}
