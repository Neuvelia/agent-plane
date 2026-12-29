package runtime

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// WorkspaceDirectories is the optional capability of a WorkspaceManager that
// maps directories into a worktree. An isolated Shell needs it because it names
// a working directory, not a repository (F3.1c, ADR-0041); an isolated Agent
// needs it when its embedded Gate names a directory (#404). Such a graph fails
// preflight when the manager lacks it. Implementations only read, resolve
// symlinks before they compare paths, and return errors that are safe to show.
// An error about the named directory itself has a DirectoryRefused() bool method
// that returns true, so that preflight can suggest how to choose another one.
type WorkspaceDirectories interface {
	// Repository returns the canonical root of the Git worktree that contains
	// an absolute cwd, or the runner's working directory for any other cwd.
	Repository(ctx context.Context, cwd string) (string, error)
	// Directory resolves cwd (against source.Root when relative) and returns its
	// path relative to the root. It fails unless the directory is inside the
	// repository and part of the base commit, so it exists in every worktree.
	Directory(ctx context.Context, source WorkspaceSource, cwd string) (string, error)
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
