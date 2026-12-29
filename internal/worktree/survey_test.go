//go:build linux || darwin

package worktree

import (
	"context"
	"path/filepath"
	"testing"
)

// The listing of what a worktree holds refuses a mount as the removal does.
//
// roadmap: F3.1-AC6
func TestContentsRefusesAWorktreeWithAMount(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	f.mounted(filepath.Join(h.Path(), "data"))
	_, err = f.mgr.Contents(context.Background(), h, f.pre.BaseSHA)
	wantCode(t, err, CodeMounted)
	wantCode(t, f.mgr.CheckTree(h), CodeMounted)
}

// Deleting a ref of a run never follows a symbolic one to its target.
//
// roadmap: F3.1-AC6
func TestDeleteRefDoesNotFollowASymbolicRef(t *testing.T) {
	src := newSource(t)
	head := gitIn(t, src, "rev-parse", "HEAD")
	gitIn(t, src, "branch", "target")
	ref := "refs/tarmind/run/integrated"
	gitIn(t, src, "symbolic-ref", ref, "refs/heads/target")
	_ = DeleteRef(context.Background(), src, ref, head) // whether it refuses depends on Git
	if got := gitIn(t, src, "rev-parse", "refs/heads/target"); got != head {
		t.Fatalf("the branch behind the ref is %q", got)
	}
}
