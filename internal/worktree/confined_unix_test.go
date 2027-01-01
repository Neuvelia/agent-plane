//go:build !windows

package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// The root and the worktree move while the checks run, and another directory
// takes the worktree's name in the root that is already open. Windows does not
// let anybody rename a directory that is open like that.
func TestRemovalDeletesOnlyTheCreatedWorktreeInTheOpenedRoot(t *testing.T) {
	f := newRemovalFixture(t)
	restore := f.failGit(t)
	moved, base := f.mgr.root+".moved", filepath.Base(f.h.Path())
	other := filepath.Join(moved, base, "other.txt")
	swap := func() {
		for _, step := range []error{
			os.Rename(f.mgr.root, moved),
			os.Mkdir(f.mgr.root, 0o700),
			os.Rename(filepath.Join(moved, base), f.h.Path()),
		} {
			if step != nil {
				t.Fatal(step)
			}
		}
		writeFile(t, other, "someone else's\n")
	}
	f.onWait = func() {
		restore()
		asked := false
		f.mgr.mountPoints = func() ([]string, error) {
			if !asked {
				asked = true
				swap()
			}
			return nil, nil
		}
	}
	err := f.mgr.Remove(context.Background(), f.h)
	if refusal := (*Error)(nil); !errors.As(err, &refusal) || refusal.Code != CodeReplaced {
		t.Errorf("error = %v, want %s", err, CodeReplaced)
	}
	for _, path := range []string{other, filepath.Join(f.h.Path(), "dir", "new.txt")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("a file was deleted: %v", err)
		}
	}
}
