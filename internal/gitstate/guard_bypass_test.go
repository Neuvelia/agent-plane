package gitstate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The agent package reads the safe message through this interface (agent.GuardFailure).
var _ interface{ GuardMessage() string } = (*GuardError)(nil)

// guardRepo is a committed repository whose root is resolved the way the
// adapters' Canonical resolves it.
func guardRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(repo(t))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// guardAround records the guard baseline of root, runs script in root as a
// file-writing agent would, and returns the guard's verdict.
func guardAround(t *testing.T, root, script string) error {
	t.Helper()
	ctx := context.Background()
	guard, err := NewGuard(ctx, root, GitControlPaths)
	if err != nil {
		return err
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script: %v %s", err, out)
	}
	return guard.Verify(ctx)
}

// requireGuardError asserts a *GuardError whose message names no path of root.
func requireGuardError(t *testing.T, root string, err error) {
	t.Helper()
	var typed *GuardError
	if !errors.As(err, &typed) {
		t.Fatalf("error=%v, want a guard error", err)
	}
	if strings.Contains(typed.Message, root) {
		t.Fatalf("guard message names a path: %q", typed.Message)
	}
}

func requireAccepted(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("ordinary Git work failed the guard: %v", err)
	}
}

// linkedTree adds a detached linked worktree of main and returns its root.
func linkedTree(t *testing.T, main string) string {
	t.Helper()
	tree := filepath.Join(t.TempDir(), "wt")
	runGit(t, main, "worktree", "add", "-q", "--detach", tree)
	resolved, err := filepath.EvalSymlinks(tree)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// commitIgnored commits a .gitignore listing pattern in d.
func commitIgnored(t *testing.T, d, pattern string) {
	t.Helper()
	write(t, d, ".gitignore", pattern+"\n")
	runGit(t, d, "add", ".gitignore")
	runGit(t, d, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "ignore")
}

// roadmap: F1.2b-AC3
func TestGuardRejectsGitControlFileWrites(t *testing.T) {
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
		"unknown file":    "mkdir -p .git/info\nprintf '/*\\n' >.git/info/sparse-checkout\n",
		"nested refs dir": "mkdir -p .git/info/refs\nprintf x >.git/info/refs/x\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			root := guardRepo(t)
			requireGuardError(t, root, guardAround(t, root, edit))
		})
	}
}

func TestGuardAcceptsWorkspaceEdits(t *testing.T) {
	root := guardRepo(t)
	requireAccepted(t, guardAround(t, root, "printf edited >a.txt\nprintf new >new.txt\n"))
}

// roadmap: F1.2b-AC3
// A linked worktree has a .git file; the guard follows it to the shared Git
// directory (hooks, config) and guards its own (config.worktree).
func TestGuardFollowsALinkedWorktreeToBothGitDirs(t *testing.T) {
	cases := map[string]string{
		"shared hook":          "printf x >\"$MAIN/.git/hooks/post-commit\"\n",
		"own config.worktree":  "printf '[core]\\n\\tbare = true\\n' >\"$MAIN/.git/worktrees/wt/config.worktree\"\n",
		"main config.worktree": "printf '[core]\\n\\tfsmonitor = /tmp/x\\n' >\"$MAIN/.git/config.worktree\"\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			main := guardRepo(t)
			tree := linkedTree(t, main)
			t.Setenv("MAIN", main)
			requireGuardError(t, tree, guardAround(t, tree, edit))
		})
	}
}

// roadmap: F1.2b-AC3
// In a linked run the main checkout's state is skipped, but not what can run
// code: the rebase and sequencer todo lists (an `exec` line runs at the
// user's next `--continue`), also through a symlinked state directory.
func TestGuardKeepsMainCheckoutTodoListsDuringLinkedRun(t *testing.T) {
	cases := map[string]string{
		"sequencer todo":   "mkdir -p \"$MAIN/.git/sequencer\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/.git/sequencer/todo\"\n",
		"rebase todo":      "mkdir -p \"$MAIN/.git/rebase-merge\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/.git/rebase-merge/git-rebase-todo\"\n",
		"symlinked rebase": "mkdir \"$MAIN/plant\"\nprintf 'exec /tmp/x\\n' >\"$MAIN/plant/git-rebase-todo\"\nln -s \"$MAIN/plant\" \"$MAIN/.git/rebase-merge\"\n",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			main := guardRepo(t)
			tree := linkedTree(t, main)
			t.Setenv("MAIN", main)
			requireGuardError(t, tree, guardAround(t, tree, edit))
		})
	}
}

// The user may keep working in the main checkout during a linked run: switch
// branches, bisect, and the non-todo state of a rebase, am or cherry-pick.
func TestGuardAcceptsMainCheckoutWorkDuringLinkedRun(t *testing.T) {
	main := guardRepo(t)
	tree := linkedTree(t, main)
	t.Setenv("MAIN", main)
	script := "/usr/bin/git -c core.hooksPath=/dev/null -C \"$MAIN\" checkout -q -b other\n" +
		"printf x >\"$MAIN/.git/BISECT_LOG\"\n" +
		"mkdir -p \"$MAIN/.git/rebase-merge\" \"$MAIN/.git/rebase-apply\" \"$MAIN/.git/sequencer\"\n" +
		"printf x >\"$MAIN/.git/rebase-merge/head-name\"\nprintf x >\"$MAIN/.git/rebase-apply/0001\"\nprintf x >\"$MAIN/.git/sequencer/head\"\n"
	requireAccepted(t, guardAround(t, tree, script))
}

// roadmap: F1.2b-AC3
// A symlinked hooks directory is followed: a hook written through the link
// lands outside the Git directory and is still rejected.
func TestGuardFollowsASymlinkedHooksDirectory(t *testing.T) {
	root := guardRepo(t)
	hooks := filepath.Join(root, ".git", "hooks")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), hooks); err != nil {
		t.Fatal(err)
	}
	requireAccepted(t, guardAround(t, root, "printf edited >a.txt\n"))
	requireGuardError(t, root, guardAround(t, root, "printf x >.git/hooks/pre-commit\n"))
}

// roadmap: F1.2b-AC3
// Hooks directories, exclude files and programs the local config names in an
// ignored workspace path (Husky's `.husky/_`, core.fsmonitor) are guarded,
// including when they do not exist before the run.
func TestGuardCoversConfigNamedPathsInIgnoredDirectories(t *testing.T) {
	cases := map[string]struct {
		config [2]string
		edit   string
	}{
		"hooks path":     {[2]string{"core.hooksPath", "local/hooks"}, "mkdir -p local/hooks\nprintf '#!/bin/sh\\n' >local/hooks/pre-commit\n"},
		"excludes file":  {[2]string{"core.excludesFile", "local/excludes"}, "mkdir -p local\nprintf 'payload.sh\\n' >local/excludes\nprintf x >payload.sh\n"},
		"fsmonitor":      {[2]string{"core.fsmonitor", "local/fsmon.sh"}, "mkdir -p local\nprintf '#!/bin/sh\\necho PRIVATE\\n' >local/fsmon.sh\n"},
		"filter program": {[2]string{"filter.x.clean", "local/clean.sh %f"}, "mkdir -p local\nprintf '#!/bin/sh\\n' >local/clean.sh\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := guardRepo(t)
			commitIgnored(t, root, "local/")
			runGit(t, root, "config", c.config[0], c.config[1])
			requireAccepted(t, guardAround(t, root, "printf edited >a.txt\n"))
			requireGuardError(t, root, guardAround(t, root, c.edit))
		})
	}
}

// fakeGitDir is a shell fragment that builds a complete fake Git directory at
// dir (relative to the workspace) whose exclude rule hides every file and whose
// object store points back at the real one.
func fakeGitDir(t *testing.T, workspace, dir string) string {
	t.Helper()
	head, err := exec.Command("/usr/bin/git", "-C", workspace, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	common, err := exec.Command("/usr/bin/git", "-C", workspace, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		t.Fatal(err)
	}
	return "mkdir -p " + dir + "/info " + dir + "/refs/heads " + dir + "/objects/info " + dir + "/hooks\n" +
		"printf '[core]\\n\\trepositoryformatversion = 0\\n\\tbare = false\\n' >" + dir + "/config\n" +
		"printf '*\\n' >" + dir + "/info/exclude\n" +
		"printf '" + strings.TrimSpace(string(head)) + "\\n' >" + dir + "/HEAD\n" +
		"printf '%s/objects\\n' '" + strings.TrimSpace(string(common)) + "' >" + dir + "/objects/info/alternates\n"
}

// roadmap: F1.2b-AC3
// `.git/commondir`, the `gitdir:` file of a linked worktree and another
// worktree's redirect files make Git read a directory the agent built; each
// is rejected.
func TestGuardRejectsGitDirectoryRedirects(t *testing.T) {
	t.Run("commondir", func(t *testing.T) {
		root := guardRepo(t)
		script := fakeGitDir(t, root, ".git/evil") + "printf 'evil\\n' >.git/commondir\n"
		requireGuardError(t, root, guardAround(t, root, script))
	})
	t.Run("gitdir file", func(t *testing.T) {
		tree := linkedTree(t, guardRepo(t))
		script := fakeGitDir(t, tree, "evil") + "printf 'gitdir: %s/evil\\n' \"$(pwd -P)\" >.git\n"
		requireGuardError(t, tree, guardAround(t, tree, script))
	})
	t.Run("other worktree", func(t *testing.T) {
		root := guardRepo(t)
		linkedTree(t, root)
		requireGuardError(t, root, guardAround(t, root, "printf 'elsewhere\\n' >.git/worktrees/wt/commondir\n"))
	})
}

// The engine adds and removes linked worktrees for isolated nodes while another
// node runs; that alone is accepted.
func TestGuardAcceptsWorktreesAddedOrRemovedDuringRun(t *testing.T) {
	root := guardRepo(t)
	t.Setenv("OLD_WT", linkedTree(t, root))
	t.Setenv("NEW_WT", filepath.Join(t.TempDir(), "new"))
	git := "/usr/bin/git -c core.hooksPath=/dev/null "
	requireAccepted(t, guardAround(t, root, git+"worktree add -q --detach \"$NEW_WT\"\n"+git+"worktree remove --force \"$OLD_WT\"\n"))
}

// roadmap: F1.2b-AC3
// A guarded file or directory that is a symlink is checked through its target:
// editing an ignored target is rejected.
func TestGuardFollowsSymlinkedGitEntries(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		root := guardRepo(t)
		commitIgnored(t, root, "local/")
		write(t, root, "local/exclude", "# none\n")
		exclude := filepath.Join(root, ".git", "info", "exclude")
		if err := os.Remove(exclude); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "local", "exclude"), exclude); err != nil {
			t.Fatal(err)
		}
		requireGuardError(t, root, guardAround(t, root, "printf 'payload.sh\\n' >local/exclude\n"))
	})
	t.Run("directory", func(t *testing.T) {
		root := guardRepo(t)
		commitIgnored(t, root, "local/")
		info, moved := filepath.Join(root, ".git", "info"), filepath.Join(root, "local", "info")
		if err := os.MkdirAll(filepath.Dir(moved), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(info, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, info); err != nil {
			t.Fatal(err)
		}
		requireGuardError(t, root, guardAround(t, root, "printf 'payload.sh\\n' >>local/info/exclude\n"))
	})
}

// With a split index, an ordinary `git add` writes a new sharedindex file;
// that is index data, not a control change.
func TestGuardAcceptsSplitIndexWrites(t *testing.T) {
	root := guardRepo(t)
	runGit(t, root, "config", "core.splitIndex", "true")
	runGit(t, root, "config", "splitIndex.maxPercentChange", "0")
	runGit(t, root, "update-index", "--split-index")
	requireAccepted(t, guardAround(t, root, "printf new >other.txt\n/usr/bin/git -c core.hooksPath=/dev/null add other.txt\n"))
}

// A Git directory beyond the guard budget fails closed instead of being
// partially guarded.
func TestGuardBeyondBudgetFailsClosed(t *testing.T) {
	root := guardRepo(t)
	bulk := filepath.Join(root, ".git", "info", "bulk")
	if err := os.MkdirAll(bulk, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= MaxGuardFiles; i++ {
		if err := os.WriteFile(filepath.Join(bulk, strconv.Itoa(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := NewGuard(context.Background(), root, GitControlPaths)
	requireGuardError(t, root, err)
	if !strings.Contains(err.Error(), "too many or too large") {
		t.Fatalf("error=%v", err)
	}
}
