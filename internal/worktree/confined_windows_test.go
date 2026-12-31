//go:build windows

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	makeJunction(t, link, target)
}

// holdOpen opens path with share mode none, so nothing else can delete it, and
// returns how to release it.
func holdOpen(t *testing.T, path string) (release func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			if err := windows.CloseHandle(handle); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(release)
	return release
}

func TestHeldFileEndsInOneGitRemovalAndAReportedFailure(t *testing.T) {
	f := newRemovalFixture(t)
	held := filepath.Join(f.h.Path(), "dir", "new.txt")
	holdOpen(t, held)
	wantCode(t, f.mgr.Remove(context.Background(), f.h), CodeRemove)
	if f.calls.started != 1 || f.waits != removalAttempts {
		t.Fatalf("git calls %d, waits %d", f.calls.started, f.waits)
	}
	if _, err := os.Lstat(held); err != nil {
		t.Fatalf("the held file: %v", err)
	}
}

func TestReleasedFileLeavesNoDirectoryAndNoRegistration(t *testing.T) {
	f := newRemovalFixture(t)
	outside := filepath.Join(filepath.Dir(f.src), "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep\n")
	makeJunction(t, filepath.Join(f.h.Path(), "dir", "junction"), outside)
	release := holdOpen(t, filepath.Join(f.h.Path(), "dir", "new.txt"))
	wantCalls := 1
	f.onWait = func() {
		if f.listed(t, f.h.Path()) {
			wantCalls = 2 // the targeted removal, only while still listed
		}
		release()
	}
	if err := f.mgr.Remove(context.Background(), f.h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.h.Path()); !os.IsNotExist(err) || f.listed(t, f.h.Path()) {
		t.Fatalf("directory: %v; worktrees: %s", err, gitIn(t, f.src, "worktree", "list"))
	}
	if f.calls.started != wantCalls {
		t.Fatalf("git calls %d, want %d", f.calls.started, wantCalls)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Fatalf("the target of the junction: %v", err)
	}
}

// Git's own removal, which runs first, must not follow a junction either.
func TestRemoveLeavesTheTargetOfAJunctionUntouched(t *testing.T) {
	f := newRemovalFixture(t)
	outside := filepath.Join(filepath.Dir(f.src), "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep\n")
	makeJunction(t, filepath.Join(f.h.Path(), "dir", "junction"), outside)
	if err := f.mgr.Remove(context.Background(), f.h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Fatalf("the target of the junction: %v", err)
	}
}
