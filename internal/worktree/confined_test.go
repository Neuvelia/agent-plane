package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// gitCalls counts the Git commands of a unit that change something.
type gitCalls struct{ started int }

func (c *gitCalls) Starting() proctree.RecordEntry { c.started++; return nil }

// removalFixture is a worktree with files of a unit in it, whose manager retries
// a failed removal without waiting on any platform.
type removalFixture struct {
	fixture
	h *Handle
	// calls counts the Git commands that change something since setup.
	calls *gitCalls
	// waits counts the retries; onWait runs before each.
	waits  int
	onWait func()
}

func newRemovalFixture(t *testing.T) *removalFixture {
	t.Helper()
	f := &removalFixture{fixture: newFixture(t), calls: &gitCalls{}, onWait: func() {}}
	src := f.pre
	src.Recorder = f.calls
	h, err := f.mgr.Create(context.Background(), src, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	f.h, f.calls.started = h, 0
	f.mgr.backoff = func(context.Context) error {
		f.waits++
		f.onWait()
		return nil
	}
	writeFile(t, filepath.Join(h.Path(), "dir", "new.txt"), "new\n")
	return f
}

// failGit makes the Git removal fail before it deletes anything, by giving the
// source repository a format Git refuses, and returns how to undo that.
func (f *removalFixture) failGit(t *testing.T) (restore func()) {
	t.Helper()
	config := filepath.Join(f.src, ".git", "config")
	original, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	f.mgr.mountPoints = func() ([]string, error) {
		if checks++; checks == 2 { // directly before Git
			writeFile(t, config, "[core]\n\trepositoryformatversion = 999\n")
		}
		return nil, nil
	}
	return func() { writeFile(t, config, string(original)) }
}

func (f *removalFixture) listed(t *testing.T, path string) bool {
	t.Helper()
	return strings.Contains(gitIn(t, f.src, "worktree", "list", "--porcelain"), filepath.ToSlash(path)+"\n")
}

func TestFailedGitRemovalIsFinishedWithoutTouchingAnythingElse(t *testing.T) {
	f := newRemovalFixture(t)
	outside := filepath.Join(filepath.Dir(f.src), "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep\n")
	linkDirectory(t, filepath.Join(f.h.Path(), "dir", "link"), outside)
	if err := os.Chmod(filepath.Join(f.h.Path(), "dir", "new.txt"), 0o400); err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(filepath.Dir(f.src), "users-own")
	gitIn(t, f.src, "worktree", "add", "--quiet", "--detach", away)
	if err := os.RemoveAll(away); err != nil {
		t.Fatal(err)
	}
	f.onWait = f.failGit(t)
	if err := f.mgr.Remove(context.Background(), f.h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.h.Path()); !os.IsNotExist(err) {
		t.Fatalf("the directory remains: %v", err)
	}
	if f.listed(t, f.h.Path()) || !f.listed(t, away) {
		t.Fatalf("registrations: %s", gitIn(t, f.src, "worktree", "list"))
	}
	if data, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(data) != "keep\n" {
		t.Fatalf("the target of the link changed: %q, %v", data, err)
	}
	// The failed removal and the targeted one.
	if f.calls.started != 2 || f.waits != 1 {
		t.Fatalf("git calls %d, waits %d", f.calls.started, f.waits)
	}
}

func TestRemovalThatStaysIncompleteIsReportedAfterBoundedRetries(t *testing.T) {
	f := newRemovalFixture(t)
	f.failGit(t) // never undone: the registration cannot be listed
	wantCode(t, f.mgr.Remove(context.Background(), f.h), CodeRemove)
	if f.waits != 1 || f.calls.started != 1 {
		t.Fatalf("git calls %d, waits %d", f.calls.started, f.waits)
	}
	if err := f.mgr.requireLive(f.h); err != nil {
		t.Fatalf("the handle is no longer tracked: %v", err)
	}
}

func TestRetriedRemovalDeletesNothingThatChanged(t *testing.T) {
	for name, test := range map[string]struct {
		change func(t *testing.T, f *removalFixture)
		code   Code
	}{
		"locked": {func(t *testing.T, f *removalFixture) {
			gitIn(t, f.src, "worktree", "lock", f.h.Path())
		}, CodeRemove},
		"another directory in its place": {func(t *testing.T, f *removalFixture) {
			if err := os.Rename(f.h.Path(), f.h.Path()+".moved"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(f.h.Path(), "dir", "new.txt"), "theirs\n")
		}, CodeReplaced},
		"another .git file": {func(t *testing.T, f *removalFixture) {
			writeFile(t, filepath.Join(f.h.Path(), gitPointer), "gitdir: elsewhere\n")
		}, CodeReplaced},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			restore := f.failGit(t)
			f.onWait = func() { restore(); test.change(t, f) }
			wantCode(t, f.mgr.Remove(context.Background(), f.h), test.code)
			if _, err := os.Stat(filepath.Join(f.h.Path(), "dir", "new.txt")); err != nil || f.waits != 1 {
				t.Fatalf("waits %d, %v", f.waits, err)
			}
		})
	}
}

func TestCancelledRemovalIsNotRetried(t *testing.T) {
	f := newRemovalFixture(t)
	f.failGit(t)
	f.mgr.backoff = func(context.Context) error { return context.Canceled }
	err := f.mgr.Remove(context.Background(), f.h)
	wantCode(t, err, CodeRemove)
	if _, err := os.Stat(filepath.Join(f.h.Path(), "dir", "new.txt")); err != nil {
		t.Fatalf("files were deleted: %v", err)
	}
}

func TestOnlyWindowsRetriesARemoval(t *testing.T) {
	if removalRetry("linux") != nil || removalRetry("darwin") != nil || removalRetry("windows") == nil {
		t.Fatal("retries are for Windows alone")
	}
}

// A root that is not the one Git ran in proves nothing about the worktree, also
// when there is nothing at its path there.
func TestAReplacedRootIsNeverReportedAsRemoved(t *testing.T) {
	for name, replace := range map[string]func(t *testing.T, root string){
		"a link": func(t *testing.T, root string) { linkDirectory(t, root, t.TempDir()) },
		"another directory": func(t *testing.T, root string) {
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"nothing": func(*testing.T, string) {},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			restore := f.failGit(t)
			moved := f.mgr.root + ".moved"
			f.onWait = func() {
				restore()
				if err := os.Rename(f.mgr.root, moved); err != nil {
					t.Fatal(err)
				}
				replace(t, f.mgr.root)
			}
			wantCode(t, f.mgr.Remove(context.Background(), f.h), CodeReplaced)
			if _, err := os.Stat(filepath.Join(moved, filepath.Base(f.h.Path()), "dir", "new.txt")); err != nil {
				t.Fatal(err)
			}
			if err := f.mgr.requireLive(f.h); err != nil || !f.listed(t, f.h.Path()) || f.calls.started != 1 {
				t.Fatalf("git calls %d, %v", f.calls.started, err)
			}
		})
	}
}

// The targeted removal follows the mount and link checks, also when the
// directory was gone before the retry.
func TestNoTargetedRemovalPastAMountOrChangedLinks(t *testing.T) {
	for name, test := range map[string]struct {
		change func(t *testing.T, f *removalFixture)
		code   Code
	}{
		"a mount in the Git directory": {func(_ *testing.T, f *removalFixture) {
			mounted := filepath.Join(f.h.metadata, "mounted")
			f.mgr.mountPoints = func() ([]string, error) { return []string{mounted}, nil }
		}, CodeMounted},
		"changed links": {func(t *testing.T, f *removalFixture) {
			writeFile(t, filepath.Join(f.h.metadata, "commondir"), "../..\n\n")
		}, CodeReplaced},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			restore := f.failGit(t)
			f.onWait = func() {
				restore()
				if err := os.RemoveAll(f.h.Path()); err != nil {
					t.Fatal(err)
				}
				test.change(t, f)
			}
			wantCode(t, f.mgr.Remove(context.Background(), f.h), test.code)
			if f.calls.started != 1 {
				t.Fatalf("git calls %d", f.calls.started)
			}
		})
	}
}

// The root is checked after every other check that precedes the targeted
// removal: here it is replaced while the mounts are listed.
func TestNoTargetedRemovalOnceTheRootWasReplaced(t *testing.T) {
	f := newRemovalFixture(t)
	restore := f.failGit(t)
	f.onWait = func() {
		restore()
		if err := os.RemoveAll(f.h.Path()); err != nil {
			t.Fatal(err)
		}
		f.mgr.mountPoints = func() ([]string, error) {
			if err := os.Rename(f.mgr.root, f.mgr.root+".moved"); err != nil {
				t.Fatal(err)
			}
			return nil, os.Mkdir(f.mgr.root, 0o700)
		}
	}
	wantCode(t, f.mgr.Remove(context.Background(), f.h), CodeReplaced)
	if f.calls.started != 1 || !f.listed(t, f.h.Path()) {
		t.Fatalf("git calls %d", f.calls.started)
	}
}

func TestOpenRootRefusesAnotherDirectory(t *testing.T) {
	f := newRemovalFixture(t)
	root, err := f.mgr.openRoot(identify(t.TempDir()))
	if refusal := (*Error)(nil); !errors.As(err, &refusal) || refusal.Code != CodeReplaced {
		t.Errorf("root %v, error = %v, want %s", root, err, CodeReplaced)
	}
}
