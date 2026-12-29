package copilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// These tests cover how this adapter uses the shared Git guard and reports its
// failures as copilot_git. The guard's own internals (what is fingerprinted,
// redirects, symlinks, budgets) are tested in internal/gitstate and, through the
// Claude adapter, in internal/agent/claudecode/gitguard_test.go.

// failingGitDir is a Workspaces whose Git directory cannot be resolved.
type failingGitDir struct{ testWorkspaces }

func (failingGitDir) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	return guardWith(ctx, root, func(context.Context, string) (gitstate.ControlPaths, error) {
		return gitstate.ControlPaths{}, errors.New("no git dir")
	})
}

// guardWith builds the shared guard around a test resolver.
func guardWith(ctx context.Context, root string, resolve gitstate.GuardResolver) (agent.GitGuard, error) {
	guard, err := gitstate.NewGuard(ctx, root, resolve)
	if err != nil {
		return nil, err
	}
	return guard, nil
}

func executeFake(t *testing.T, workspace, body string, refs ...string) (agent.AgentExecutionOutput, error) {
	t.Helper()
	return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, body)}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: workspace, Task: "t", EnvironmentRefs: refs})
}

func requireKind(t *testing.T, err error, kind agent.ErrorKind) {
	t.Helper()
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.Kind != kind {
		t.Fatalf("error=%v, want kind %s", err, kind)
	}
	assertNoPrivate(t, err.Error())
}

// roadmap: F1.2f-AC3
func TestGitControlFileWritesAreRejected(t *testing.T) {
	cases := map[string]string{
		"new hook":        "printf '#!/bin/sh\necho PRIVATE_HOOK\n' >.git/hooks/pre-commit\n",
		"changed hook":    "printf 'changed' >>.git/hooks/pre-commit.sample\n",
		"deleted hook":    "rm .git/hooks/pre-commit.sample\n",
		"config":          "printf '[core]\n\thooksPath = x\n' >>.git/config\n",
		"attributes":      "mkdir -p .git/info\nprintf '* filter=x\n' >.git/info/attributes\n",
		"exclude":         "mkdir -p .git/info\nprintf 'payload.sh\n' >>.git/info/exclude\nprintf x >payload.sh\n",
		"config.worktree": "printf '[core]\n\thooksPath = x\n' >.git/config.worktree\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := executeFake(t, repo(t), edit+emit(recAnswer, recResult))
			requireKind(t, err, "copilot_git")
			if out.Summary != "" || out.ChangedFiles != nil || out.Artifacts != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

func TestGitControlFilesUnchangedRunSucceeds(t *testing.T) {
	d := repo(t)
	out, err := executeFake(t, d, "printf edited >file.txt\n"+emit(recAnswer, recResult))
	if err != nil || out.Summary != "done" || len(out.ChangedFiles) != 1 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// roadmap: F1.2f-AC3
// The guard runs whatever the outcome of the child: a hook planted before a
// nonzero exit, a failure result (which cancels the process), a denied tool that
// ran or an invalid result is reported as copilot_git, not hidden behind the
// run's own failure.
func TestGitControlWriteIsRejectedOnEveryFailurePath(t *testing.T) {
	plant := "printf '#!/bin/sh\\necho PRIVATE_HOOK\\n' >.git/hooks/pre-commit\n"
	cases := map[string]string{
		"nonzero exit":       "exit 1\n",
		"failure result":     emit(recFailure) + "exit 1\n",
		"denied tool ran":    emit(recShellTU, recShellTR) + "while :; do /bin/sleep 1; done\n",
		"missing result":     "",
		"unparseable result": emit(answerRecord(`{"summary":""}`), recResult),
	}
	for name, tail := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := executeFake(t, repo(t), plant+tail)
			requireKind(t, err, "copilot_git")
			if out.Summary != "" || out.ChangedFiles != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

func TestGitDirResolutionFailureFailsClosed(t *testing.T) {
	_, err := Adapter{configBoundary: tempRoot(t), Workspaces: failingGitDir{}, Binary: fake(t, emit(recAnswer, recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	requireKind(t, err, "copilot_git")
}

// roadmap: F1.2f-AC3
// A linked worktree has a .git file; the guard must follow it to the shared Git
// directory, where the hooks and config live.
func TestLinkedWorktreeGuardsSharedGitDir(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "-b", "side", tree)
	t.Setenv("COMMON_GIT_DIR", filepath.Join(main, ".git"))
	if _, err := executeFake(t, tree, "printf edited >file.txt\n"+emit(recAnswer, recResult), "COMMON_GIT_DIR"); err != nil {
		t.Fatalf("unchanged worktree run failed: %v", err)
	}
	_, err := executeFake(t, tree, "printf x >\"$COMMON_GIT_DIR/hooks/post-commit\"\n"+emit(recAnswer, recResult), "COMMON_GIT_DIR")
	requireKind(t, err, "copilot_git")
}

// A copilot_git result keeps the process-tree termination record of a cancelled
// child, so the trace still shows how the tree was stopped.
func TestGitGuardFailureKeepsTerminationRecord(t *testing.T) {
	body := "printf x >.git/hooks/pre-commit\n" + emit(recShellTU, recShellTR) + "while :; do /bin/sleep 1; done\n"
	_, err := executeFake(t, repo(t), body)
	requireKind(t, err, "copilot_git")
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.ProcessTermination() == nil {
		t.Fatalf("termination record lost: %v", err)
	}
}

// nilGuardWorkspaces returns no guard and no error.
type nilGuardWorkspaces struct {
	testWorkspaces
	typed bool
}

func (w nilGuardWorkspaces) GitGuard(context.Context, string) (agent.GitGuard, error) {
	if w.typed {
		var guard *gitstate.Guard
		return guard, nil
	}
	return nil, nil
}

// roadmap: F1.2f-AC3
// A port that yields no guard fails closed before the child starts.
func TestNilGitGuardFailsClosedBeforeTheChildStarts(t *testing.T) {
	for _, typed := range []bool{false, true} {
		marker := filepath.Join(t.TempDir(), "started")
		t.Setenv("CHILD_MARKER", marker)
		a := Adapter{configBoundary: tempRoot(t), Workspaces: nilGuardWorkspaces{typed: typed}, Binary: fake(t, "printf x >\"$CHILD_MARKER\"\n"+emit(recAnswer, recResult))}
		_, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"CHILD_MARKER"}})
		requireKind(t, err, "copilot_git")
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("typed=%v: the child started", typed)
		}
	}
}

// The adapter without a Workspaces port fails closed as copilot_workspace.
func TestMissingWorkspacesPortFailsClosed(t *testing.T) {
	_, err := Adapter{configBoundary: tempRoot(t), Binary: fake(t, emit(recAnswer, recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	requireKind(t, err, "copilot_workspace")
	if !strings.Contains(err.Error(), "no Git workspace evidence") {
		t.Fatalf("error=%v", err)
	}
}
