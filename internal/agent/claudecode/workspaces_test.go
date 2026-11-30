package claudecode

import (
	"context"

	"agentplane/internal/gitstate"
)

// testWorkspaces is the test-side implementation of the Git evidence port that
// cmd/agentplane supplies in production. Test imports are not subject to the
// production layer rules.
type testWorkspaces struct{}

func (testWorkspaces) Canonical(ctx context.Context, workspace string) (string, error) {
	return gitstate.CanonicalWorkspace(ctx, workspace)
}

func (testWorkspaces) Begin(ctx context.Context, root string) (Observation, error) {
	before, err := gitstate.SnapshotNow(ctx, root)
	if err != nil {
		return nil, err
	}
	ignored, err := gitstate.IgnoredInventory(ctx, root)
	if err != nil {
		return nil, err
	}
	return testObservation{root: root, before: before, ignored: ignored}, nil
}

// GitControl maps gitstate's control locations onto the adapter's port type.
func (testWorkspaces) GitControl(ctx context.Context, root string) (GitControl, error) {
	paths, err := gitstate.GitControlPaths(ctx, root)
	if err != nil {
		return GitControl{}, err
	}
	return GitControl{Dirs: paths.Dirs, Hooks: paths.Hooks, Files: paths.Files}, nil
}

func (testWorkspaces) Confined(root, rel string) bool {
	_, err := gitstate.ConfinedPath(root, rel)
	return err == nil
}

type testObservation struct {
	root    string
	before  gitstate.Snapshot
	ignored map[string]bool
}

func (o testObservation) Changed(ctx context.Context) ([]string, error) {
	after, err := gitstate.SnapshotAfter(ctx, o.root, o.before, o.ignored)
	if err != nil {
		return nil, err
	}
	return gitstate.ChangedSnapshots(o.before, after), nil
}
