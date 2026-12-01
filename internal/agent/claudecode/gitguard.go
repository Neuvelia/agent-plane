package claudecode

import (
	"context"
	"reflect"

	"agentplane/internal/agent"
)

// newGitGuard records the baseline of the Git control files through the
// Workspaces port. The guard itself is shared by every adapter (gitstate); this
// adapter only reports its failures as claude_git.
func (a Adapter) newGitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	guard, err := a.Workspaces.GitGuard(ctx, root)
	if err != nil {
		return nil, gitFailure(err)
	}
	if isNilGuard(guard) {
		// Fail closed before the child starts: no guard means no verification.
		return nil, fail("git", "cannot resolve the Git directory (Git 2.5 or later is required)", nil)
	}
	return guard, nil
}

// verifyGit fails with claude_git when a guarded Git file changed during the run.
func verifyGit(ctx context.Context, guard agent.GitGuard) error {
	if err := guard.Verify(ctx); err != nil {
		return gitFailure(err)
	}
	return nil
}

// isNilGuard reports a nil interface or one holding a nil pointer. It does not
// see a nil map, func, chan or slice guard, or a non-nil value whose Verify is
// broken; those are composition errors the nil-guard test cannot catch, and
// the adapter-table guard conformance test (cmd/agentplane) covers the wiring.
func isNilGuard(guard agent.GitGuard) bool {
	if guard == nil {
		return true
	}
	value := reflect.ValueOf(guard)
	return value.Kind() == reflect.Ptr && value.IsNil()
}

func gitFailure(err error) error {
	message, cause := agent.GuardFailure(err)
	return fail("git", message, cause)
}
