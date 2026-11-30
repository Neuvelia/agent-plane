package claudecode

import (
	"context"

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
	return guard, nil
}

// verifyGit fails with claude_git when a guarded Git file changed during the run.
func verifyGit(ctx context.Context, guard agent.GitGuard) error {
	if err := guard.Verify(ctx); err != nil {
		return gitFailure(err)
	}
	return nil
}

func gitFailure(err error) error {
	message, cause := agent.GuardFailure(err)
	return fail("git", message, cause)
}
