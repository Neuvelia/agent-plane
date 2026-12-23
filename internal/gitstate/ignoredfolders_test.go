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
	withIgnored, err := countStatus(context.Background(), dir, listIgnored)
	if err != nil {
		t.Fatal(err)
	}
	if got := ignoredFolders(dir, withIgnored); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	plain, err := countStatus(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := ignoredFolders(dir, plain); len(got) != 0 {
		t.Fatalf("plain listing: got %v", got)
	}
	// .gitignore and plain/f are untracked, kept/ign/tracked is staged.
	counted := WorkingTreeCount{Modified: 1, Untracked: 2}
	if a, b := parseStatus(withIgnored), parseStatus(plain); a != counted || b != counted {
		t.Fatalf("counts %+v with ignored entries, %+v without; want %+v", a, b, counted)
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

type irregularEntry struct {
	os.DirEntry
	name string
}

func (e irregularEntry) Name() string    { return e.name }
func (irregularEntry) Type() os.FileMode { return os.ModeIrregular }

// Issue #324: an entry that may be a folder but cannot be inspected fails the
// walk; one that is gone does not.
func TestNameWalkFailsForAnEntryItCannotInspect(t *testing.T) {
	t.Cleanup(func() { readDir = os.ReadDir })
	for _, tc := range []struct {
		name  string
		fails bool
	}{{name: "gone"}, {name: "nul\x00byte", fails: true}} {
		readDir = func(string) ([]os.DirEntry, error) {
			return []os.DirEntry{irregularEntry{name: tc.name}}, nil
		}
		if err := (nameWalk{}).check(context.Background(), t.TempDir()); (err != nil) != tc.fails {
			t.Errorf("%q: got %v", tc.name, err)
		}
	}
}
