package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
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

// requireNoGitDir checks got against the documented no-git-dir path, stated here
// independently of noGitDir: /dev/null, or the git executable on Windows. A
// relative value would resolve inside the worktree.
func requireNoGitDir(t *testing.T, name, got string) {
	t.Helper()
	want := "/dev/null"
	if runtime.GOOS == "windows" {
		want = gitBinary(t)
	}
	if got != want || !filepath.IsAbs(got) {
		t.Fatalf("%s = %q, want the absolute path %q", name, got, want)
	}
}

func TestEnvironmentSetsHomeAndKeepsUserGitFilesOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads USERPROFILE on Windows
	env := Environment(gitBinary(t))
	for _, want := range []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"} {
		if !slices.Contains(env, want) {
			t.Fatalf("environment lacks %q: %v", want, env)
		}
	}
	requireNoGitDir(t, "XDG_CONFIG_HOME", envValue(env, "XDG_CONFIG_HOME"))
}

func TestEnvironmentAllowsNoTransportAndNoLazyFetch(t *testing.T) {
	env := Environment(gitBinary(t))
	for _, want := range []string{"GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1"} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %q: %v", want, env)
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
			runGit(t, d, "config", key, "~/tarmind-test")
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

func envValue(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// plantUserConfig writes a hostile user configuration (global config, and an
// ignore and attributes file in both XDG locations) under home.
func plantUserConfig(t *testing.T, home string) {
	t.Helper()
	cfg := "[alias]\n\tapzz = status\n[core]\n\thooksPath = " + filepath.ToSlash(home) + "/hooks\n[user]\n\tname = global-user\n"
	files := map[string]string{
		filepath.Join(home, ".gitconfig"):                   cfg,
		filepath.Join(home, "xdg", "git", "config"):         cfg,
		filepath.Join(home, ".config", "git", "config"):     cfg,
		filepath.Join(home, "xdg", "git", "ignore"):         "user.log\n",
		filepath.Join(home, ".config", "git", "ignore"):     "user.log\n",
		filepath.Join(home, "xdg", "git", "attributes"):     "* -diff\n",
		filepath.Join(home, ".config", "git", "attributes"): "* -diff\n",
	}
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Issue #324 (F1.8): a user's global and XDG configuration (aliases, hooks
// path, identity, default ignore and attributes files) is not applied on any OS.
func TestRunIgnoresUserGlobalAndXDGConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	plantUserConfig(t, home)
	dir := runTestRepo(t)
	for _, key := range []string{"alias.apzz", "user.name"} {
		res, err := Run(context.Background(), dir, RunOptions{}, "config", "--get", key)
		if err == nil || res.ExitCode != 1 {
			t.Fatalf("%s leaked from the user's global config: %q %v", key, res.Stdout, err)
		}
	}
	res, err := Run(context.Background(), dir, RunOptions{}, "config", "--get", "core.hooksPath")
	if err != nil {
		t.Fatalf("read core.hooksPath: %v", err)
	}
	requireNoGitDir(t, "core.hooksPath", strings.TrimSpace(string(res.Stdout)))
	if err := os.WriteFile(filepath.Join(dir, "user.log"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ignored, err := IgnoredInventory(context.Background(), dir)
	if err != nil || ignored["user.log"] {
		t.Fatalf("the user's default ignore file was applied: ignored=%v err=%v", ignored, err)
	}
	res, err = Run(context.Background(), dir, RunOptions{}, "check-attr", "diff", "--", "user.log")
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "user.log: diff: unspecified" {
		t.Fatalf("the user's default attributes file was applied: %q %v", res.Stdout, err)
	}
}

// On Windows "NUL" is the null device only as a whole name; as a path component
// it is a relative name inside the working directory. A worktree that holds
// NUL\git\ignore (created with a \\?\ path) must neither break Git nor have
// that ignore file applied.
func TestRunIsNotAffectedByANULDirectoryInTheWorktree(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("NUL is a relative path component only on Windows")
	}
	dir := runTestRepo(t)
	nul := `\\?\` + dir + `\NUL`
	t.Cleanup(func() { _ = os.RemoveAll(nul) })
	if err := os.MkdirAll(nul+`\git`, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nul+`\git\ignore`, []byte("*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "untracked.txt", "x")
	if _, err := Run(context.Background(), dir, RunOptions{}, "status", "--porcelain"); err != nil {
		t.Fatalf("a NUL directory in the worktree broke the runner: %v", err)
	}
	ignored, err := IgnoredInventory(context.Background(), dir)
	if err != nil || ignored["untracked.txt"] {
		t.Fatalf("the worktree's NUL ignore file was applied: ignored=%v err=%v", ignored, err)
	}
}
