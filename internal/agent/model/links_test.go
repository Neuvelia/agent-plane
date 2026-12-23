package model

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("symbolic links cannot be created here: %v", err)
	}
}

func TestSymbolicLinksAreNeverWrittenThrough(t *testing.T) {
	outside := tree(t, map[string]string{"f": "x\n"})
	root := tree(t, map[string]string{"real/f": "x\n"})
	link(t, filepath.Join(outside, "f"), filepath.Join(root, "file"))
	link(t, outside, filepath.Join(root, "parent"))
	link(t, "real", filepath.Join(root, "inside"))
	link(t, filepath.Join(outside, "gone"), filepath.Join(root, "dangling"))
	before, beforeOutside := snapshot(t, root), snapshot(t, outside)
	for _, reply := range []string{
		edit("file", "x\n", "y\n"),
		edit("parent/f", "x\n", "y\n"),
		create("parent/new", "y\n"),
		create("parent/deep/new", "y\n"),
		edit("inside/f", "x\n", "y\n"),
		create("dangling", "y\n"),
	} {
		allowed := []string{"file", "parent/f", "parent/new", "parent/deep/new", "inside/f", "dangling"}
		_, err := Apply(root, allowed, reply)
		got := rejected(t, err)
		if got.Kind != KindOutOfScope || got.Reason != reasonSymlink {
			t.Errorf("%q: %v", reply, got)
		}
	}
	if !reflect.DeepEqual(snapshot(t, root), before) || !reflect.DeepEqual(snapshot(t, outside), beforeOutside) {
		t.Fatal("a tree changed")
	}
}

func TestWorkspaceMayItselfBeReachedThroughALink(t *testing.T) {
	real := tree(t, map[string]string{"a": "x\n"})
	alias := filepath.Join(t.TempDir(), "alias")
	link(t, real, alias)
	if _, err := Apply(alias, []string{"a"}, edit("a", "x\n", "y\n")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, real, "a"); got != "y\n" {
		t.Fatalf("a = %q", got)
	}
}

// A rule whose parent is a link is not looked up behind the link.
func TestDirectoryBehindALinkIsNotACallerError(t *testing.T) {
	outside := tree(t, map[string]string{"sub/f": "x\n"})
	root := t.TempDir()
	link(t, outside, filepath.Join(root, "link"))
	_, err := Apply(root, []string{"link/sub"}, edit("link/sub", "x\n", "y\n"))
	if got := rejected(t, err); got.Reason != reasonSymlink || !got.FromWorkspace() {
		t.Fatal(got)
	}
}
