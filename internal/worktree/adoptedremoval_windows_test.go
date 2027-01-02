//go:build windows

package worktree

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The manager of these tests is the one NewManager makes on Windows.
func newWindowsLeftover(t *testing.T) *leftoverFixture {
	t.Helper()
	f := newLeftoverFixture(t)
	manager, err := NewManager(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if !manager.directoryFirst || manager.backoff == nil {
		t.Fatal("Windows does not remove the directory of an adopted worktree first")
	}
	f.mgr = manager
	return f
}

// roadmap: F3.1-AC7
func TestWindowsAdoptedWorktreeLosesItsRegistrationLast(t *testing.T) {
	registrationGoesLast(t, newWindowsLeftover(t))
}

// roadmap: F3.1-AC7
func TestWindowsAdoptFinishesARemovalThatALockedFileStopped(t *testing.T) {
	f := newWindowsLeftover(t)
	h := f.adopt(t)
	held := filepath.Join(f.path, "dir", "new.txt")
	release := holdOpen(t, held)
	refusal := f.wantRefusal(t, f.mgr.Remove(context.Background(), h), CodeRemove)
	if !strings.Contains(refusal.Message, strconv.Quote(held)) || !strings.Contains(refusal.Message, "Close the program") {
		t.Errorf("message %q", refusal.Message)
	}
	if !f.listed(t, f.path) {
		t.Error("the registration is gone while the directory is there")
	}
	release()
	f.remove(t)
}

// roadmap: F3.1-AC7
func TestWindowsAdoptDropsTheRegistrationOfAnEmptyLeftover(t *testing.T) {
	emptyLeftover(t, newWindowsLeftover(t))
}

// roadmap: F3.1-AC7
func TestWindowsAdoptDropsTheRegistrationOfAMissingDirectory(t *testing.T) {
	missingDirectory(t, newWindowsLeftover(t))
}

// roadmap: F3.1-AC4
func TestWindowsAdoptMatchesOtherSpellingsOfThePath(t *testing.T) {
	t.Run("drive letter", func(t *testing.T) {
		otherSpelling(t, func(_ *testing.T, path string) string {
			if drive := strings.ToLower(path[:1]); drive != path[:1] {
				return drive + path[1:]
			}
			return strings.ToUpper(path[:1]) + path[1:]
		})
	})
	t.Run("short name", func(t *testing.T) { otherSpelling(t, shortName) })
}

// shortName returns the 8.3 name of an existing path. The required tests of the
// Windows workflow allow no skip, so there the volume must have such names.
func shortName(t *testing.T, path string) string {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(name, &buffer[0], uint32(len(buffer)))
	if err != nil {
		t.Fatal(err)
	}
	short := windows.UTF16ToString(buffer[:n])
	if short == path {
		t.Skip("the volume has no 8.3 names")
	}
	return short
}
