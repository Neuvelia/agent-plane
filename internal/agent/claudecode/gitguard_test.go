package claudecode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agentplane/internal/agent"
	"agentplane/internal/gitstate"
)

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

// fakeGitDir is a shell fragment that builds a complete fake Git directory at
// $1 (relative to the workspace) whose exclude rule hides every file and whose
// object store points back at the real one.
func fakeGitDir(t *testing.T, workspace, dir string) string {
	t.Helper()
	head, err := exec.Command("/usr/bin/git", "-C", workspace, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	objects, err := exec.Command("/usr/bin/git", "-C", workspace, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		t.Fatal(err)
	}
	return "mkdir -p " + dir + "/info " + dir + "/refs/heads " + dir + "/objects/info " + dir + "/hooks\n" +
		"printf '[core]\\n\\trepositoryformatversion = 0\\n\\tbare = false\\n' >" + dir + "/config\n" +
		"printf '*\\n' >" + dir + "/info/exclude\n" +
		"printf '" + strings.TrimSpace(string(head)) + "\\n' >" + dir + "/HEAD\n" +
		"printf '%s/objects\\n' '" + strings.TrimSpace(string(objects)) + "' >" + dir + "/objects/info/alternates\n"
}

// roadmap: F1.2b-AC3
// `.git/commondir` makes Git take config, hooks, excludes and refs from
// another directory; the guard sees both the new file and the redirect.
func TestCommondirRedirectIsRejected(t *testing.T) {
	d := repo(t)
	body := fakeGitDir(t, d, ".git/evil") + "printf 'evil\\n' >.git/commondir\nprintf payload >payload.sh\n" + emit(recResult)
	out, err := executeFake(t, d, body)
	requireKind(t, err, "claude_git")
	if out.ChangedFiles != nil {
		t.Fatalf("output accepted: %+v", out)
	}
}

// roadmap: F1.2b-AC3
// In a linked worktree the workspace's `.git` is a `gitdir:` file; pointing it
// at a directory the agent built is rejected.
func TestLinkedWorktreeGitFileRedirectIsRejected(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "-b", "side", tree)
	body := fakeGitDir(t, tree, "evil") +
		"cp \"$(sed -n 's/^gitdir: //p' .git)/index\" evil/index\n" +
		"printf 'gitdir: %s/evil\\n' \"$(pwd -P)\" >.git\nprintf payload >payload.sh\n" + emit(recResult)
	out, err := executeFake(t, tree, body)
	requireKind(t, err, "claude_git")
	if out.ChangedFiles != nil {
		t.Fatalf("output accepted: %+v", out)
	}
}

// roadmap: F1.2b-AC3
// Any new file in the Git directory is rejected, not only files on a list.
func TestUnknownNewGitFileIsRejected(t *testing.T) {
	_, err := executeFake(t, repo(t), "mkdir -p .git/info\nprintf '/*\\n' >.git/info/sparse-checkout\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// roadmap: F1.2b-AC3
// A guarded file that was a symlink before the run is checked through its
// target: editing an ignored target file is rejected.
func TestSymlinkedGitFileTargetEditIsRejected(t *testing.T) {
	d := repo(t)
	commitIgnored(t, d, "local/")
	if err := os.MkdirAll(filepath.Join(d, "local"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "local", "exclude"), []byte("# none\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exclude := filepath.Join(d, ".git", "info", "exclude")
	if err := os.Remove(exclude); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d, "local", "exclude"), exclude); err != nil {
		t.Fatal(err)
	}
	_, err := executeFake(t, d, "printf 'payload.sh\\n' >local/exclude\nprintf x >payload.sh\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// roadmap: F1.2b-AC3
// Another linked worktree's redirect files are guarded too.
func TestOtherWorktreeRedirectIsRejected(t *testing.T) {
	main := repo(t)
	gitTest(t, main, "worktree", "add", "-q", "-b", "side", filepath.Join(t.TempDir(), "wt"))
	_, err := executeFake(t, main, "printf 'elsewhere\\n' >.git/worktrees/wt/commondir\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// The engine adds and removes linked worktrees for isolated nodes while another
// node runs; that alone must not fail the run.
func TestWorktreesAddedOrRemovedDuringRunAreAccepted(t *testing.T) {
	main := repo(t)
	old := filepath.Join(t.TempDir(), "old")
	gitTest(t, main, "worktree", "add", "-q", "--detach", old)
	t.Setenv("OLD_WT", old)
	t.Setenv("NEW_WT", filepath.Join(t.TempDir(), "new"))
	git := "/usr/bin/git -c core.hooksPath=/dev/null "
	body := git + "worktree add -q --detach \"$NEW_WT\"\n" + git + "worktree remove --force \"$OLD_WT\"\nprintf edited >file.txt\n" + emit(recResult)
	out, err := executeFake(t, main, body, "OLD_WT", "NEW_WT")
	if err != nil || len(out.ChangedFiles) != 1 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// A Git directory beyond the guard budget fails closed instead of being
// partially guarded.
func TestGitDirectoryBeyondGuardBudgetFailsClosed(t *testing.T) {
	d := repo(t)
	big := filepath.Join(d, ".git", "info", "bulk")
	if err := os.MkdirAll(big, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= gitstate.MaxGuardFiles; i++ {
		if err := os.WriteFile(filepath.Join(big, strconv.Itoa(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := executeFake(t, d, emit(recResult))
	requireKind(t, err, "claude_git")
	if !strings.Contains(err.Error(), "too many or too large") {
		t.Fatalf("error=%v", err)
	}
}

// roadmap: F1.2b-AC3
// A program the local config runs from the workspace (here core.fsmonitor,
// which every `git status` runs) is guarded even in an ignored path.
func TestConfigNamedProgramInIgnoredPathIsGuarded(t *testing.T) {
	d := repo(t)
	commitIgnored(t, d, "tools/")
	if err := os.MkdirAll(filepath.Join(d, "tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "tools", "fsmon.sh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	gitTest(t, d, "config", "core.fsmonitor", "tools/fsmon.sh")
	gitTest(t, d, "config", "filter.x.clean", "scripts/clean.sh %f")
	if _, err := executeFake(t, d, "printf edited >file.txt\n"+emit(recResult)); err != nil {
		t.Fatalf("unchanged run failed: %v", err)
	}
	for name, edit := range map[string]string{
		"rewrite fsmonitor": "printf '#!/bin/sh\\necho PRIVATE\\n' >tools/fsmon.sh\n",
		"create filter":     "mkdir -p scripts\nprintf '#!/bin/sh\\n' >scripts/clean.sh\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := executeFake(t, d, edit+emit(recResult))
			requireKind(t, err, "claude_git")
		})
	}
}

// roadmap: F1.2b-AC3
// A symlinked directory inside the Git directory (git-new-workdir and other
// tools link info/) is followed: editing an exclude file through it is
// rejected even though the target lies in an ignored path.
func TestSymlinkedGitSubdirectoryIsFollowed(t *testing.T) {
	d := repo(t)
	commitIgnored(t, d, "local/")
	info := filepath.Join(d, ".git", "info")
	moved := filepath.Join(d, "local", "info")
	if err := os.MkdirAll(filepath.Dir(moved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(info, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, info); err != nil {
		t.Fatal(err)
	}
	_, err := executeFake(t, d, "printf 'payload.sh\\n' >>local/info/exclude\nprintf x >payload.sh\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// A directory named like Git data (refs) below the top of the Git directory
// is not skipped.
func TestDataDirectoryNamesAreSkippedOnlyAtTheTop(t *testing.T) {
	_, err := executeFake(t, repo(t), "mkdir -p .git/info/refs\nprintf x >.git/info/refs/x\n"+emit(recResult))
	requireKind(t, err, "claude_git")
}

// An isolated node runs in a linked worktree; the user may keep working in the
// main checkout (switch branches, bisect, rebase) without failing it.
func TestMainCheckoutWorkDuringLinkedRunIsAccepted(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "--detach", tree)
	t.Setenv("MAIN", main)
	git := "/usr/bin/git -c core.hooksPath=/dev/null -C \"$MAIN\" "
	body := git + "checkout -q -b other\n" + "printf '%s\\n' x >\"$MAIN/.git/BISECT_LOG\"\nprintf edited >file.txt\n" + emit(recResult)
	out, err := executeFake(t, tree, body, "MAIN")
	if err != nil || len(out.ChangedFiles) != 1 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// roadmap: F1.2b-AC3
// In a linked run the main checkout's state is skipped, but not what can run
// code: `config.worktree` (config) and the rebase and sequencer todo lists
// (an `exec` line runs at the user's next `--continue`).
func TestMainCheckoutCodeCarriersAreGuardedDuringLinkedRun(t *testing.T) {
	cases := map[string]string{
		"config.worktree":  "printf '[core]\\n\\tfsmonitor = /tmp/x\\n' >\"$MAIN/.git/config.worktree\"\n",
		"sequencer todo":   "mkdir -p \"$MAIN/.git/sequencer\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/.git/sequencer/todo\"\n",
		"rebase todo":      "mkdir -p \"$MAIN/.git/rebase-merge\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/.git/rebase-merge/git-rebase-todo\"\n",
		"symlinked rebase": "mkdir \"$MAIN/plant\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/plant/git-rebase-todo\"\nln -s \"$MAIN/plant\" \"$MAIN/.git/rebase-merge\"\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			main := repo(t)
			tree := filepath.Join(t.TempDir(), "wt")
			gitTest(t, main, "worktree", "add", "-q", "--detach", tree)
			t.Setenv("MAIN", main)
			_, err := executeFake(t, tree, edit+emit(recResult), "MAIN")
			requireKind(t, err, "claude_git")
		})
	}
}

// The rest of the main checkout's rebase or sequencer state is the user's
// ordinary work and does not fail a linked run.
func TestMainCheckoutRebaseStateDuringLinkedRunIsAccepted(t *testing.T) {
	main := repo(t)
	tree := filepath.Join(t.TempDir(), "wt")
	gitTest(t, main, "worktree", "add", "-q", "--detach", tree)
	t.Setenv("MAIN", main)
	body := "mkdir -p \"$MAIN/.git/rebase-merge\" \"$MAIN/.git/rebase-apply\" \"$MAIN/.git/sequencer\"\n" +
		"printf x >\"$MAIN/.git/rebase-merge/head-name\"\nprintf x >\"$MAIN/.git/rebase-apply/0001\"\nprintf x >\"$MAIN/.git/sequencer/head\"\n" + emit(recResult)
	if _, err := executeFake(t, tree, body, "MAIN"); err != nil {
		t.Fatalf("main checkout rebase state failed the run: %v", err)
	}
}

// With a split index, an ordinary `git add` (an IDE refresh, a Shell node)
// writes a new sharedindex file; that is index data, not a control change.
func TestSplitIndexWritesAreAccepted(t *testing.T) {
	d := repo(t)
	gitTest(t, d, "config", "core.splitIndex", "true")
	gitTest(t, d, "config", "splitIndex.maxPercentChange", "0")
	gitTest(t, d, "update-index", "--split-index")
	body := "printf new >other.txt\n/usr/bin/git -c core.hooksPath=/dev/null add other.txt\n" + emit(recResult)
	if _, err := executeFake(t, d, body); err != nil {
		t.Fatalf("split-index write failed the run: %v", err)
	}
}

// A claude_git result keeps the process-tree termination record of a
// cancelled child, so the trace still shows how the tree was stopped.
func TestGitGuardFailureKeepsTerminationRecord(t *testing.T) {
	body := "printf x >.git/hooks/pre-commit\n" + emit(`{"type":"result","subtype":"error_max_turns","is_error":true}`) + "while :; do /bin/sleep 1; done\n"
	_, err := executeFake(t, repo(t), body)
	requireKind(t, err, "claude_git")
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.ProcessTermination() == nil {
		t.Fatalf("termination record lost: %v", err)
	}
}

// redirectingWorkspaces reports a different Git directory after the first
// resolution, as a redirect the fingerprints might not show would.
type redirectingWorkspaces struct {
	testWorkspaces
	calls *int
}

func (w redirectingWorkspaces) GitGuard(ctx context.Context, root string) (agent.GitGuard, error) {
	return guardWith(ctx, root, func(ctx context.Context, root string) (gitstate.ControlPaths, error) {
		control, err := gitstate.GitControlPaths(ctx, root)
		*w.calls++
		if *w.calls > 1 {
			control.Dirs = append(control.Dirs, filepath.Join(root, "elsewhere"))
		}
		return control, err
	})
}

// The locations are resolved again after the run; a redirect fails the run
// even when no fingerprinted file changed.
func TestReresolvedGitLocationChangeIsRejected(t *testing.T) {
	calls := 0
	a := Adapter{Workspaces: redirectingWorkspaces{calls: &calls}, Binary: fake(t, emit(recResult))}
	_, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	requireKind(t, err, "claude_git")
	if !strings.Contains(err.Error(), "different Git directory") {
		t.Fatalf("error=%v", err)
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

// A port that yields no guard fails closed before the child starts.
func TestNilGitGuardFailsClosedBeforeTheChildStarts(t *testing.T) {
	for _, typed := range []bool{false, true} {
		marker := filepath.Join(t.TempDir(), "started")
		t.Setenv("CHILD_MARKER", marker)
		a := Adapter{Workspaces: nilGuardWorkspaces{typed: typed}, Binary: fake(t, "printf x >\"$CHILD_MARKER\"\n"+emit(recResult))}
		_, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"CHILD_MARKER"}})
		requireKind(t, err, "claude_git")
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("typed=%v: the child started", typed)
		}
	}
}
