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
	cases := []struct{ key, value, want string }{
		{"core.hookspath", ".husky/_", "/repo/.husky/_"},
		{"core.excludesfile", "~/ignore", filepath.Join(home, "ignore")},
		{"include.path", "extra.inc", "/repo/.git/extra.inc"},
		{"includeif.gitdir:/x/.path", "../up.inc", "/repo/up.inc"},
		{"core.attributesfile", "/abs/../attrs", "/attrs"},
		{"core.excludesfile", "~other/ignore", ""},
	}
	for _, c := range cases {
		if got := referencePath("/repo", "/repo/.git/config", c.key, c.value); got != c.want {
			t.Errorf("%s=%s: got %q, want %q", c.key, c.value, got, c.want)
		}
	}
}
