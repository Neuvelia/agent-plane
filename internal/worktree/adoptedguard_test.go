package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// registerThroughLink makes the registration name the worktree through a link,
// and returns the link and the place below another directory that the same name
// has once the link leads there.
func (f *leftoverFixture) registerThroughLink(t *testing.T) (repoint func(), elsewhere string) {
	t.Helper()
	base := canonical(t, t.TempDir())
	alias, other := filepath.Join(base, "alias"), filepath.Join(base, "other")
	linkDirectory(t, alias, f.root)
	writeFile(t, filepath.Join(f.metadata, "gitdir"), filepath.ToSlash(filepath.Join(alias, filepath.Base(f.path), gitPointer))+"\n")
	return func() {
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		linkDirectory(t, alias, other)
	}, filepath.Join(other, filepath.Base(f.path))
}

// Git follows the stored path. A copy of the worktree, with its .git file, is
// what Git would accept and delete there.
//
// roadmap: F3.1-AC6
func TestNoDirectoryIsDeletedThroughARepointedLink(t *testing.T) {
	for name, copied := range map[string]bool{"to a copy of the worktree": true, "to nothing": false} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			repoint, elsewhere := f.registerThroughLink(t)
			h := f.adopt(t)
			if copied {
				if err := os.CopyFS(elsewhere, os.DirFS(f.path)); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Dir(elsewhere), 0o755); err != nil {
				t.Fatal(err)
			}
			repoint()
			f.wantRefusal(t, f.mgr.Remove(context.Background(), h), CodeReplaced)
			if _, err := os.Stat(filepath.Join(elsewhere, "dir", "new.txt")); copied && err != nil {
				t.Error(err)
			}
		})
	}
}

// This covers only the window between the last check and Git's first look at the
// path: there Git keeps a directory whose .git file does not name the
// registration. A directory that appears after that look, inside the Git
// process, is deleted without such a check (observed with Git 2.43.0 on Linux);
// no test here covers that.
func TestGitRefusesAStrangersDirectoryInTheLastWindow(t *testing.T) {
	for name, pointer := range map[string]string{"no .git file": "", "another .git file": "gitdir: elsewhere\n"} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			repoint, elsewhere := f.registerThroughLink(t)
			h := f.adopt(t)
			theirs := filepath.Join(elsewhere, "theirs.txt")
			f.git.before = func() {
				writeFile(t, theirs, "theirs\n")
				if pointer != "" {
					writeFile(t, filepath.Join(elsewhere, gitPointer), pointer)
				}
				repoint()
			}
			wantCode(t, f.mgr.Remove(context.Background(), h), CodeRemove)
			if _, err := os.Stat(theirs); err != nil || f.git.started != 1 {
				t.Errorf("git calls %d, %v", f.git.started, err)
			}
		})
	}
}

// Without its registration the rest of a stopped removal could not be proven.
//
// roadmap: F3.1-AC6
func TestAdoptedRemovalKeepsADirectoryWithoutItsRegistration(t *testing.T) {
	for name, retry := range map[string]bool{"at once": false, "before a retry": true} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			h := f.adopt(t)
			drop := func() {
				if err := os.RemoveAll(f.metadata); err != nil {
					t.Fatal(err)
				}
			}
			if retry {
				f.obstruct(t)
				f.onWait = drop
			} else {
				drop()
			}
			wantCode(t, f.mgr.Remove(context.Background(), h), CodeReplaced)
			if _, err := os.Stat(filepath.Join(f.path, "dir", "new.txt")); err != nil || f.git.started != 0 {
				t.Errorf("git calls %d, %v", f.git.started, err)
			}
		})
	}
}

func TestCancelledAdoptedRemovalDeletesNothing(t *testing.T) {
	limited := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), time.Hour)
	}
	unlimited := func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	for name, test := range map[string]struct {
		context func() (context.Context, context.CancelFunc)
		retry   bool
	}{
		"at once":              {unlimited, false},
		"at once with a limit": {limited, false},
		"before a retry":       {unlimited, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			h := f.adopt(t)
			ctx, cancel := test.context()
			defer cancel()
			if test.retry {
				release := f.obstruct(t)
				f.onWait = func() { release(); cancel() }
			} else {
				cancel()
			}
			err := f.mgr.Remove(ctx, h)
			const want = "the removal was interrupted before the worktree was removed completely; run the command again"
			if refusal := f.wantRefusal(t, err, CodeRemove); !errors.Is(err, context.Canceled) || refusal.Message != want {
				t.Errorf("error %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.path, "dir", "new.txt")); err != nil {
				t.Error(err)
			}
		})
	}
}

// Git lists one worktree at the path, but it is not the one that was proven.
func TestNoRegistrationIsDroppedOnceAnotherOneTookItsPlace(t *testing.T) {
	f := newLeftoverFixture(t)
	f.deleteDirectory(t)
	h := f.adopt(t)
	other := filepath.Join(filepath.Dir(f.metadata), "other")
	if err := os.Rename(f.metadata, other); err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.mgr.Remove(context.Background(), h), CodeRemove)
	if _, err := os.Lstat(other); err != nil || f.git.started != 0 {
		t.Errorf("git calls %d, %v", f.git.started, err)
	}
}

func TestAdoptKeepsTheRegistrationWhileTheRecordedDirectoryIsElsewhere(t *testing.T) {
	f := newLeftoverFixture(t)
	f.deleteDirectory(t)
	recorded := filepath.Join(filepath.Dir(f.src), "earlier", filepath.Base(f.path))
	writeFile(t, filepath.Join(recorded, "keep.txt"), "keep\n")
	h, err := f.mgr.Adopt(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA, RecordedPath: recorded})
	f.wantRefusal(t, err, CodeNotProven)
	if h == nil || h.Path() != recorded {
		t.Errorf("handle %+v, want %s", h, recorded)
	}
}

// A worktree of the user with the same last name is another one.
func TestAMissingDirectoryIsNotConfusedWithItsNamesake(t *testing.T) {
	f := newLeftoverFixture(t)
	namesake := filepath.Join(filepath.Dir(f.src), "users", filepath.Base(f.path))
	gitIn(t, f.src, "worktree", "add", "--quiet", "--detach", namesake)
	f.deleteDirectory(t)
	f.remove(t)
	if _, err := os.Stat(filepath.Join(namesake, "a.txt")); err != nil || !f.listed(t, namesake) {
		t.Errorf("the namesake is gone: %v", err)
	}
}
