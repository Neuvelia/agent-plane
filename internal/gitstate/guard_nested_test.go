package gitstate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func writeEntry(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("gitdir: elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A .git entry that appears anywhere below the workspace makes Git read another
// repository there, so the guard refuses it, in ignored folders too.
func TestGuardRejectsANewGitEntryBelowTheWorkspace(t *testing.T) {
	for _, entry := range []string{"sub/.git", "build/deep/sub/.git", "sub/.GIT"} {
		t.Run(entry, func(t *testing.T) {
			root := guardRepo(t)
			writeEntry(t, filepath.Join(root, ".git", "info", "exclude"))
			guard, err := NewGuard(context.Background(), root, GitControlPaths)
			if err != nil {
				t.Fatal(err)
			}
			writeEntry(t, filepath.Join(root, filepath.FromSlash(entry)))
			var refused *GuardError
			if err := guard.Verify(context.Background()); !errors.As(err, &refused) {
				t.Fatalf("a new %s was accepted: %v", entry, err)
			}
		})
	}
}

// Entries that were there before, and files behind a link, are not new.
func TestGuardAcceptsGitEntriesItDidNotSeeAppear(t *testing.T) {
	root := guardRepo(t)
	writeEntry(t, filepath.Join(root, "vendor", "lib", ".git"))
	outside := t.TempDir()
	guard, err := NewGuard(context.Background(), root, GitControlPaths)
	if err != nil {
		t.Fatal(err)
	}
	writeEntry(t, filepath.Join(root, "vendor", "lib", "new.txt"))
	writeEntry(t, filepath.Join(outside, ".git"))
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Logf("symlinks are not available: %v", err)
	}
	requireAccepted(t, guard.Verify(context.Background()))
}

func TestNestedGitWalkFailsClosedBeyondItsLimit(t *testing.T) {
	root := t.TempDir()
	writeEntry(t, filepath.Join(root, "a", "b"))
	if _, err := nestedGitEntries(context.Background(), root, 1); !errors.Is(err, errWorkspaceBudget) {
		t.Fatalf("got %v", err)
	}
}

// A folder below the workspace that vanished, or that this user may not list, is
// passed over; anything else fails the walk.
func TestNestedGitWalkPassesOverUnlistedFoldersOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		isRoot bool
		err    error
		passed bool
	}{
		"vanished":       {false, fs.ErrNotExist, true},
		"not permitted":  {false, fs.ErrPermission, true},
		"other failure":  {false, errors.ErrUnsupported, false},
		"root vanished":  {true, fs.ErrNotExist, false},
		"root forbidden": {true, fs.ErrPermission, false},
	} {
		if got := unlisted(tc.isRoot, &fs.PathError{Op: "open", Path: "x", Err: tc.err}); (got == nil) != tc.passed {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestNestedGitWalkPassesOverAFolderItMayNotList(t *testing.T) {
	root := t.TempDir()
	closed := filepath.Join(root, "closed")
	writeEntry(t, filepath.Join(closed, "file"))
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if _, err := nestedGitEntries(context.Background(), root, maxWorkspaceEntries); err != nil {
		t.Fatal(err)
	}
}
