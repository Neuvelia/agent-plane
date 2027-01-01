package worktree

import (
	"path/filepath"
	"testing"
)

// A golden proof checks the same base commit out, with or without isolation.
func TestPreflightGoldenRefusesACaseCollisionOnTheDefaultVolume(t *testing.T) {
	src := newSource(t)
	gitIn(t, src, "update-ref", "HEAD", commitTree(t, src, "Dir/a", "dir/b"))
	_, err := PreflightGolden(t.Context(), src, filepath.Join(filepath.Dir(src), "missing", "wt"))
	wantCode(t, err, CodeCaseCollision)
}
