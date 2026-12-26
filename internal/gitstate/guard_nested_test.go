package gitstate

import (
	"context"
	"errors"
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
