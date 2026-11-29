package claudecode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"agentplane/internal/agent"
)

// failingGitDir is a Workspaces whose Git directory cannot be resolved.
type failingGitDir struct{ testWorkspaces }

func (failingGitDir) GitControl(context.Context, string) (GitControl, error) {
	return GitControl{}, errors.New("no git dir")
}

func executeFake(t *testing.T, workspace, body string, refs ...string) (agent.AgentExecutionOutput, error) {
	t.Helper()
	return Adapter{Workspaces: testWorkspaces{}, Binary: fake(t, body)}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: workspace, Task: "t", EnvironmentRefs: refs})
}

func requireKind(t *testing.T, err error, kind agent.ErrorKind) {
	t.Helper()
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.Kind != kind {
		t.Fatalf("error=%v, want kind %s", err, kind)
	}
	assertNoPrivate(t, err.Error())
}

// roadmap: F1.2b-AC3
func TestGitControlFileWritesAreRejected(t *testing.T) {
	cases := map[string]string{
		"new hook":        "printf '#!/bin/sh\necho PRIVATE_HOOK\n' >.git/hooks/pre-commit\n",
		"changed hook":    "printf 'changed' >>.git/hooks/pre-commit.sample\n",
		"deleted hook":    "rm .git/hooks/pre-commit.sample\n",
		"config":          "printf '[core]\n\thooksPath = x\n' >>.git/config\n",
		"attributes":      "mkdir -p .git/info\nprintf '* filter=x\n' >.git/info/attributes\n",
		"hook mode":       "chmod 0700 .git/hooks/pre-commit.sample\n",
		"config deletion": "rm .git/config\n",
		"exclude":         "mkdir -p .git/info\nprintf 'payload.sh\n' >>.git/info/exclude\nprintf x >payload.sh\n",
		"config.worktree": "printf '[core]\n\thooksPath = x\n' >.git/config.worktree\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := executeFake(t, repo(t), edit+emit(recResult))
			requireKind(t, err, "claude_git")
			if out.Summary != "" || out.ChangedFiles != nil || out.Artifacts != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

func TestGitControlFilesUnchangedRunSucceeds(t *testing.T) {
	d := repo(t)
	out, err := executeFake(t, d, "printf edited >file.txt\n"+emit(recResult))
	if err != nil || out.Summary != "done" || len(out.ChangedFiles) != 1 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestGitDirResolutionFailureFailsClosed(t *testing.T) {
	_, err := Adapter{Workspaces: failingGitDir{}, Binary: fake(t, emit(recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	requireKind(t, err, "claude_git")
}

// A linked worktree has a .git file; the guard must follow it to the shared Git
// directory, where the hooks and config live.
func TestLinkedWorktreeGuardsSharedGitDir(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "-b", "side", tree)
	if info, err := os.Stat(filepath.Join(tree, ".git")); err != nil || info.IsDir() {
		t.Fatalf("expected a .git file: %v", err)
	}
	t.Setenv("COMMON_GIT_DIR", filepath.Join(main, ".git"))
	if _, err := executeFake(t, tree, "printf edited >file.txt\n"+emit(recResult), "COMMON_GIT_DIR"); err != nil {
		t.Fatalf("unchanged worktree run failed: %v", err)
	}
	_, err := executeFake(t, tree, "printf x >\"$COMMON_GIT_DIR/hooks/post-commit\"\n"+emit(recResult), "COMMON_GIT_DIR")
	requireKind(t, err, "claude_git")
}

// A linked worktree's own Git directory holds config.worktree; it is guarded too.
func TestLinkedWorktreeGuardsItsOwnGitDir(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "-b", "side", tree)
	t.Setenv("WORKTREE_GIT_DIR", filepath.Join(main, ".git", "worktrees", "wt"))
	_, err := executeFake(t, tree, "printf '[core]\\n\\tbare = true\\n' >\"$WORKTREE_GIT_DIR/config.worktree\"\n"+emit(recResult), "WORKTREE_GIT_DIR")
	requireKind(t, err, "claude_git")
}

// A symlinked hooks directory is followed: a hook written through the link
// lands outside the Git directory and must still fail the run.
func TestSymlinkedHooksDirectoryIsGuarded(t *testing.T) {
	d := repo(t)
	shared := t.TempDir()
	hooks := filepath.Join(d, ".git", "hooks")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, hooks); err != nil {
		t.Fatal(err)
	}
	if _, err := executeFake(t, d, "printf edited >file.txt\n"+emit(recResult)); err != nil {
		t.Fatalf("unchanged symlinked hooks run failed: %v", err)
	}
	_, err := executeFake(t, d, "printf x >.git/hooks/pre-commit\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// roadmap: F1.2b-AC3
// The guard runs whatever the outcome of the child: a hook planted before a
// nonzero exit, a failure result (which cancels the process) or an invalid
// result is reported as claude_git, not hidden behind the run's own failure.
func TestGitControlWriteIsRejectedOnEveryFailurePath(t *testing.T) {
	plant := "printf '#!/bin/sh\\necho PRIVATE_HOOK\\n' >.git/hooks/pre-commit\n"
	cases := map[string]string{
		"nonzero exit":       "exit 1\n",
		"failure result":     emit(`{"type":"result","subtype":"error_max_turns","is_error":true}`) + "while :; do /bin/sleep 1; done\n",
		"missing result":     "",
		"unparseable result": emit(`{"type":"result","subtype":"success","structured_output":{"summary":""}}`),
	}
	for name, tail := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := executeFake(t, repo(t), plant+tail)
			requireKind(t, err, "claude_git")
			if out.Summary != "" || out.ChangedFiles != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

// commitIgnored commits a .gitignore listing pattern in d.
func commitIgnored(t *testing.T, d, pattern string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d, ".gitignore"), []byte(pattern+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, d, "add", ".gitignore")
	gitTest(t, d, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "ignore")
}

// roadmap: F1.2b-AC3
// A hooks directory named by core.hooksPath inside an ignored workspace path
// (the Husky layout) is invisible to the changed-file evidence, so it is
// guarded like .git/hooks, including when it does not exist before the run.
func TestIgnoredHooksPathIsGuarded(t *testing.T) {
	for name, setup := range map[string]bool{"existing": true, "created by the run": false} {
		t.Run(name, func(t *testing.T) {
			d := repo(t)
			gitTest(t, d, "config", "core.hooksPath", ".husky/_")
			commitIgnored(t, d, ".husky/_")
			if setup {
				if err := os.MkdirAll(filepath.Join(d, ".husky", "_"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := executeFake(t, d, "printf edited >file.txt\n"+emit(recResult)); err != nil {
				t.Fatalf("unchanged hooks path run failed: %v", err)
			}
			_, err := executeFake(t, d, "mkdir -p .husky/_\nprintf '#!/bin/sh\\n' >.husky/_/pre-commit\n"+emit(recResult))
			requireKind(t, err, "claude_git")
		})
	}
}

// roadmap: F1.2b-AC3
// An ignored core.excludesFile could hide a new file from the untracked
// listing; it is guarded.
func TestIgnoredExcludesFileIsGuarded(t *testing.T) {
	d := repo(t)
	gitTest(t, d, "config", "core.excludesFile", "local/excludes")
	commitIgnored(t, d, "local/")
	_, err := executeFake(t, d, "mkdir -p local\nprintf 'payload.sh\\n' >local/excludes\nprintf x >payload.sh\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}
