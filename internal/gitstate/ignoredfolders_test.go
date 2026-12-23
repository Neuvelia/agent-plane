package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Issue #324 (F2.5e): only a folder that an ignore rule matches is skipped, not
// one that holds ignored files or a tracked file.
func TestIgnoredFoldersAreOnlyThoseARuleMatches(t *testing.T) {
	dir := anyRepo(t)
	write(t, dir, ".gitignore", "ign/\n*.log\n")
	for _, name := range []string{"ign/sub/f", "deep/ign/f", "logs/a.log", "plain/f", "kept/ign/tracked", "kept/ign/other"} {
		write(t, dir, name, "x")
	}
	anyGit(t, dir, "add", "-f", "kept/ign/tracked")
	want := map[string]bool{filepath.Join(dir, "ign"): true, filepath.Join(dir, "deep", "ign"): true}
	if got := ignoredFolders(context.Background(), dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestIgnoredFoldersAreEmptyWhenGitFails(t *testing.T) {
	if got := ignoredFolders(context.Background(), t.TempDir()); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

// Issue #324 (F2.5e): the walk lists no skipped folder and every other one.
func TestNameWalkListsNoSkippedFolder(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ign/sub/f", "x")
	write(t, root, "src/f", "x")
	var listed []string
	readDir = func(dir string) ([]os.DirEntry, error) {
		listed = append(listed, dir)
		return os.ReadDir(dir)
	}
	t.Cleanup(func() { readDir = os.ReadDir })
	walk := nameWalk{skip: map[string]bool{filepath.Join(root, "ign"): true}}
	if err := walk.check(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if want := []string{root, filepath.Join(root, "src")}; !reflect.DeepEqual(listed, want) {
		t.Fatalf("listed %q, want %q", listed, want)
	}
}
