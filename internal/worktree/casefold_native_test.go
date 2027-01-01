//go:build windows || darwin

package worktree

import (
	"path/filepath"
	"testing"
)

// The volume of a temporary folder on a Windows or macOS runner is
// case-insensitive.
func TestPreflightRefusesACaseCollisionOnTheDefaultVolume(t *testing.T) {
	src := newSource(t)
	base := commitTree(t, src, "Dir/a", "dir/b")
	root := filepath.Join(filepath.Dir(src), "missing", "wt")
	_, err := PreflightAt(t.Context(), src, root, base)
	wantCode(t, err, CodeCaseCollision)
}
