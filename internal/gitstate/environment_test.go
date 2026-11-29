package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvironmentSetsHomeAndKeepsUserGitFilesOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	env := Environment("/usr/bin/git")
	for _, want := range []string{"HOME=" + home, "XDG_CONFIG_HOME=/dev/null", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"} {
		if !slices.Contains(env, want) {
			t.Fatalf("environment lacks %q: %v", want, env)
		}
	}
}

// Without a known home directory HOME is left out, as before issue #253.
func TestEnvironmentWithoutHomeOmitsIt(t *testing.T) {
	t.Setenv("HOME", "")
	for _, kv := range Environment("/usr/bin/git") {
		if len(kv) >= 5 && kv[:5] == "HOME=" {
			t.Fatalf("unexpected %q", kv)
		}
	}
}

// Issue #253: a `~/` path in the repository's local config made Git exit 128
// on every command, so the workspace was reported as not a Git worktree.
func TestTildePathsInLocalConfigDoNotBreakGit(t *testing.T) {
	for _, key := range []string{"core.attributesFile", "core.excludesFile", "core.hooksPath", "include.path"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			d := repo(t)
			runGit(t, d, "config", key, "~/agentplane-test")
			ctx := context.Background()
			if _, err := CanonicalWorkspace(ctx, d); err != nil {
				t.Fatalf("CanonicalWorkspace: %v", err)
			}
			before, err := SnapshotNow(ctx, d)
			if err != nil {
				t.Fatalf("SnapshotNow: %v", err)
			}
			write(t, d, "new.txt", "x")
			ignored, err := IgnoredInventory(ctx, d)
			if err != nil {
				t.Fatalf("IgnoredInventory: %v", err)
			}
			after, err := SnapshotAfter(ctx, d, before, ignored)
			if err != nil || !slices.Contains(ChangedSnapshots(before, after), "new.txt") {
				t.Fatalf("changed=%v err=%v", ChangedSnapshots(before, after), err)
			}
			if _, err := Capture(ctx, d); err != nil {
				t.Fatalf("Capture: %v", err)
			}
		})
	}
}

// The expanded path is the user's file, so a `~/` excludes file in the local
// config hides what it lists, exactly as `git status` does for the user.
func TestTildeExcludesFileIsApplied(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "repo-ignore"), []byte("local.log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := repo(t)
	runGit(t, d, "config", "core.excludesFile", "~/repo-ignore")
	write(t, d, "local.log", "x")
	ignored, err := IgnoredInventory(context.Background(), d)
	if err != nil || !ignored["local.log"] {
		t.Fatalf("ignored=%v err=%v", ignored, err)
	}
}

// HOME must not switch on the per-user default ignore file
// (~/.config/git/ignore): evidence follows the repository's rules only.
func TestUserDefaultIgnoreFileIsNotApplied(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(filepath.Join(home, ".config", "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "git", "ignore"), []byte("user.log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := repo(t)
	write(t, d, "user.log", "x")
	ignored, err := IgnoredInventory(context.Background(), d)
	if err != nil || ignored["user.log"] {
		t.Fatalf("ignored=%v err=%v", ignored, err)
	}
}
