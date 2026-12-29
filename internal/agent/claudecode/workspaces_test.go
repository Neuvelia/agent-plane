package claudecode

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// testWorkspaces is the test-side implementation of the Git evidence port that
// cmd/tarmind supplies in production. Test imports are not subject to the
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

// GitGuard builds the shared guard from gitstate, as cmd/tarmind does.
func (testWorkspaces) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	guard, err := gitstate.NewGuard(ctx, root, gitstate.GitControlPaths)
	if err != nil {
		return nil, err
	}
	return guard, nil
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
