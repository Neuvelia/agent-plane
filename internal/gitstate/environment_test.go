package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/gitlocate"
)

// gitBinary is the Git the product would run, so these tests do not assume a
// POSIX /usr/bin/git.
func gitBinary(t *testing.T) string {
	t.Helper()
	p, err := gitlocate.ResolveGit()
	if err != nil {
		t.Skipf("no git: %v", err)
	}
	return p
}

func TestEnvironmentSetsHomeAndKeepsUserGitFilesOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads USERPROFILE on Windows
	env := Environment(gitBinary(t))
	for _, want := range []string{"HOME=" + home, "XDG_CONFIG_HOME=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"} {
		if !slices.Contains(env, want) {
			t.Fatalf("environment lacks %q: %v", want, env)
		}
	}
}

// Without a known home directory HOME is left out, as before issue #253.
func TestEnvironmentWithoutHomeOmitsIt(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	for _, kv := range Environment(gitBinary(t)) {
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

// Issue #324 (F1.8): the controlled environment uses the platform null device,
// so a user's global and XDG config (aliases, hooks path, identity) is not read
// on any OS, including Windows where "/dev/null" does not exist.
func TestRunIgnoresUserGlobalAndXDGConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	cfg := "[alias]\n\tapzz = status\n[core]\n\thooksPath = " + filepath.ToSlash(home) + "/hooks\n[user]\n\tname = global-user\n"
	for _, p := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(home, "xdg", "git", "config"), filepath.Join(home, ".config", "git", "config")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := runTestRepo(t)
	for _, key := range []string{"alias.apzz", "user.name"} {
		res, err := Run(context.Background(), dir, RunOptions{}, "config", "--get", key)
		if err == nil || res.ExitCode != 1 {
			t.Fatalf("%s leaked from the user's global config: %q %v", key, res.Stdout, err)
		}
	}
	res, err := Run(context.Background(), dir, RunOptions{}, "config", "--get", "core.hooksPath")
	if err != nil || strings.TrimSpace(string(res.Stdout)) != os.DevNull {
		t.Fatalf("core.hooksPath must be the null device, got %q %v", res.Stdout, err)
	}
}
