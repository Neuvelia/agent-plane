//go:build windows

package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func junctionFixture(t *testing.T) fixture {
	t.Helper()
	root := newSource(t)
	writeFile(t, filepath.Join(root, "sub", "dir", "tracked.txt"), "base\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "tracked directory")
	return fixtureForSource(t, root)
}

// A source alias may lead to a base tree. A tracked path redirected to a
// sibling with the same name prefix must fail before mapping it into a checkout.
//
// roadmap: F3.1-AC2
func TestDirectoryResolvesWindowsJunctionsBeforeCheckingBounds(t *testing.T) {
	f := junctionFixture(t)
	parent := filepath.Join(f.src, "sub")
	makeJunction(t, filepath.Join(f.src, "alias"), parent)
	relative := filepath.Join("sub", "dir")
	got, err := Directory(t.Context(), f.pre, filepath.Join("alias", "dir"))
	if err != nil || got != relative {
		t.Fatalf("internal alias = %q, %v; want %q", got, err, relative)
	}

	sibling := f.src + "-outside"
	if err := os.Rename(parent, sibling); err != nil {
		t.Fatal(err)
	}
	makeJunction(t, parent, sibling)
	for _, path := range []string{relative, filepath.Join(f.src, relative)} {
		got, err := Directory(t.Context(), f.pre, path)
		refusal := wantCode(t, err, CodeDirectory)
		if got != "" || !strings.Contains(refusal.Message, "outside the source repository") {
			t.Errorf("Directory(%q) = %q, %v; want outside-source refusal", path, got, err)
		}
	}
}

// Once mapped, even a junction to another directory inside the checkout is
// a replacement. A parent pointing back to the source could expose its files.
//
// roadmap: F3.1-AC2
func TestCheckDirectoryRefusesWindowsJunctionReplacements(t *testing.T) {
	relative := filepath.Join("sub", "dir")
	for _, component := range []string{relative, "sub"} {
		t.Run(component, func(t *testing.T) {
			f := junctionFixture(t)
			handle := f.create(t, nodeA)
			if err := handle.CheckDirectory(relative); err != nil {
				t.Fatalf("unchanged directory: %v", err)
			}
			path := filepath.Join(handle.Path(), component)
			moved := path + ".moved"
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(f.src, component)
			if component == relative {
				target = moved
			}
			makeJunction(t, path, target)
			wantCode(t, handle.CheckDirectory(relative), CodeReplaced)
		})
	}
}

// Isolated Shell units do not bring the worktrees of golden patches with them:
// those stay refused on Windows.
func TestPreflightGoldenIsRefusedOnWindows(t *testing.T) {
	_, err := PreflightGolden(t.Context(), newSource(t), filepath.Join(t.TempDir(), "wt"))
	wantCode(t, err, CodePlatform)
}
