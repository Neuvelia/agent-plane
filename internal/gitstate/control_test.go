package gitstate

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

// roadmap: F1.2b-AC3
func TestGitControlPathsReadsLocalConfigReferences(t *testing.T) {
	d := repo(t)
	runGit(t, d, "config", "core.hooksPath", ".husky/_")
	runGit(t, d, "config", "core.excludesFile", "local/excludes")
	runGit(t, d, "config", "core.attributesFile", "/abs/attributes")
	runGit(t, d, "config", "include.path", "extra.inc")
	runGit(t, d, "config", "includeIf.onbranch:main.path", "/abs/branch.inc")
	runGit(t, d, "config", "user.name", "not a reference")
	paths, err := GitControlPaths(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	gitDir, _ := filepath.EvalSymlinks(filepath.Join(d, ".git"))
	want := ControlPaths{
		Dirs:  []string{gitDir},
		Hooks: []string{filepath.Join(d, ".husky", "_")},
		Files: []string{filepath.Join(d, "local", "excludes"), "/abs/attributes", filepath.Join(gitDir, "extra.inc"), "/abs/branch.inc"},
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("got  %+v\nwant %+v", paths, want)
	}
}

func TestGitControlPathsWithoutReferencesIsOnlyTheGitDir(t *testing.T) {
	d := repo(t)
	paths, err := GitControlPaths(context.Background(), d)
	if err != nil || len(paths.Dirs) != 1 || paths.Hooks != nil || paths.Files != nil {
		t.Fatalf("paths=%+v err=%v", paths, err)
	}
}

func TestReferencePathPlacesValuesTheWayGitReadsThem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir reads USERPROFILE on Windows
	root := t.TempDir()
	abs := filepath.Join(root, "abs")
	cases := []struct{ key, value, want string }{
		{"core.hookspath", ".husky/_", filepath.Join(root, ".husky", "_")},
		{"core.excludesfile", "~/ignore", filepath.Join(home, "ignore")},
		{"include.path", "extra.inc", filepath.Join(root, ".git", "extra.inc")},
		{"includeif.gitdir:/x/.path", "../up.inc", filepath.Join(root, "up.inc")},
		{"core.attributesfile", abs + "/../attrs", filepath.Join(root, "attrs")},
		{"core.excludesfile", "~other/ignore", ""},
	}
	for _, c := range cases {
		if got := referencePath(root, filepath.Join(root, ".git", "config"), c.key, c.value); got != c.want {
			t.Errorf("%s=%s: got %q, want %q", c.key, c.value, got, c.want)
		}
	}
}

// roadmap: F1.2b-AC3
// Any local config value naming a workspace path is a control location (a
// program Git runs from the worktree root); bare words and paths outside the
// workspace are not. An included config file is read too.
func TestGitControlPathsFollowsProgramPathsInConfigValues(t *testing.T) {
	d := repo(t)
	gitDir, _ := filepath.EvalSymlinks(filepath.Join(d, ".git"))
	runGit(t, d, "config", "core.fsmonitor", "tools/fsmon.sh")
	runGit(t, d, "config", "filter.x.clean", `"scripts/clean.sh" %f`)
	runGit(t, d, "config", "alias.go", "!bin/go-run --fast")
	runGit(t, d, "config", "core.pager", "less")
	runGit(t, d, "config", "diff.y.textconv", "/usr/bin/strings")
	runGit(t, d, "config", "remote.origin.url", "https://example.invalid/x/y.git")
	runGit(t, d, "config", "branch.main.merge", "refs/heads/main")
	runGit(t, d, "config", "credential.helper", "store --file https://example.invalid/creds")
	runGit(t, d, "config", "include.path", "extra.inc")
	write(t, gitDir, "extra.inc", "[merge \"z\"]\n\tdriver = ./merge/driver.sh %O %A %B\n")
	paths, err := GitControlPaths(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(d, "tools", "fsmon.sh"), filepath.Join(d, "scripts", "clean.sh"), filepath.Join(d, "bin", "go-run"),
		filepath.Join(gitDir, "extra.inc"), filepath.Join(d, "merge", "driver.sh"),
	}
	if !reflect.DeepEqual(paths.Files, want) {
		t.Fatalf("files\ngot  %v\nwant %v", paths.Files, want)
	}
}
