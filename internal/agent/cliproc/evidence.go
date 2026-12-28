package cliproc

import (
	"context"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// Workspaces is the Git workspace evidence port every CLI adapter shares. The
// composition root implements it over internal/gitstate (cmd/tarmind
// gitEvidence), so no adapter imports the Git adapter (R2). Its four methods
// predate the shared package; they moved here unchanged from each adapter.
type Workspaces interface {
	// Canonical resolves the workspace to its non-bare Git worktree root.
	Canonical(ctx context.Context, workspace string) (string, error)
	// Begin records the baseline (snapshot and initially ignored paths) before
	// the child starts.
	Begin(ctx context.Context, root string) (Observation, error)
	// GitGuard fingerprints the Git control files of root (hooks, config,
	// exclude rules, redirects) and returns the guard that verifies them after
	// the run. The composition root builds it with gitstate.NewGuard. Its
	// failures carry a safe message that the adapter reports as <prefix>_git.
	GitGuard(ctx context.Context, root string) (agent.GitGuard, error)
	// Confined reports whether rel, a slash-separated path under root, is a safe
	// Git path that stays inside the workspace.
	Confined(root, rel string) bool
}

// Observation compares the workspace with the baseline taken by Begin.
type Observation interface {
	// Changed returns the sorted unique workspace-relative paths that differ
	// from the baseline.
	Changed(ctx context.Context) ([]string, error)
}

// Fail builds an adapter's safe error from a diagnostic code suffix
// ("workspace" or "git"), a safe message and a retained cause; each adapter
// passes its own constructor, which adds its <prefix>_ error kind.
type Fail func(code, message string, cause error) error

// GitEvidence binds the Workspaces port to one adapter's error constructor.
// Its messages are the same for every adapter; only the kind prefix differs.
type GitEvidence struct {
	Workspaces Workspaces
	Fail       Fail
}

// Canonical resolves the workspace through the port. A nil port fails with the
// workspace code: no evidence means no run.
func (e GitEvidence) Canonical(ctx context.Context, workspace string) (string, error) {
	if e.Workspaces == nil {
		return "", e.Fail("workspace", "no Git workspace evidence is configured", nil)
	}
	root, err := e.Workspaces.Canonical(ctx, workspace)
	if err != nil {
		return "", e.Fail("workspace", "workspace must be a non-bare initialized Git worktree root", err)
	}
	return root, nil
}

// Begin records the Git baseline of root before the child starts.
func (e GitEvidence) Begin(ctx context.Context, root string) (Observation, error) {
	value, err := e.Workspaces.Begin(ctx, root)
	if err != nil {
		return nil, e.Fail("git", "cannot inspect Git workspace", err)
	}
	return value, nil
}

// Changed returns the Git-observed changes since the baseline as sorted unique
// files with observed provenance; Git snapshots are the only evidence.
func (e GitEvidence) Changed(ctx context.Context, observation Observation) ([]agent.ChangedFile, error) {
	paths, err := observation.Changed(ctx)
	if err != nil {
		return nil, e.Fail("git", "cannot inspect Git workspace after execution", err)
	}
	files := make([]agent.ChangedFile, 0, len(paths))
	for _, path := range paths {
		files = append(files, agent.ChangedFile{Path: path, Provenance: agent.ProvenanceObserved})
	}
	return files, nil
}

// WorkspaceRelative returns the slash-separated workspace-relative form of a
// path the model reported, or false when it is not confirmed to lie inside the
// workspace as a safe Git path. This only gates what may be projected as a
// reported file; Git snapshots remain the sole evidence of changes.
func WorkspaceRelative(workspaces Workspaces, root, reported string) (string, bool) {
	path := reported
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	if !Within(root, path) {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if workspaces == nil || !workspaces.Confined(root, rel) {
		return "", false
	}
	return rel, true
}
