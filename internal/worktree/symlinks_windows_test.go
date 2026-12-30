package worktree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateRefusesDisabledSymlinksInLinkedWorktree(t *testing.T) {
	source := newSource(t)
	base := linkedBase(t, source)
	root := filepath.Join(filepath.Dir(source), "wt")
	gitIn(t, source, "config", "core.symlinks", "true")
	writeFile(t, filepath.Join(source, ".git", "extra"), "[core]\n\tsymlinks = false\n")
	appendTo(t, filepath.Join(source, ".git", "config"), "[includeIf \"gitdir:**/worktrees/**\"]\n\tpath = extra\n")
	pre, err := PreflightAt(t.Context(), source, root, base)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	before := gitIn(t, source, "worktree", "list", "--porcelain")
	_, err = manager.Create(t.Context(), pre, "run", "node")
	wantCode(t, err, CodeSymlinksUnsupported)
	if _, err := os.Lstat(filepath.Join(root, directoryName("run", "node"))); !os.IsNotExist(err) {
		t.Fatalf("the unfinished worktree was left behind: %v", err)
	}
	if after := gitIn(t, source, "worktree", "list", "--porcelain"); after != before {
		t.Fatalf("worktree registration changed: %q, want %q", after, before)
	}
}
