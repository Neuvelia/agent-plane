//go:build !windows

package worktree

import (
	"path/filepath"
	"testing"
)

func TestAdoptMatchesOtherSpellingsOfThePath(t *testing.T) {
	otherSpelling(t, func(t *testing.T, path string) string {
		alias := filepath.Join(canonical(t, t.TempDir()), "alias")
		linkDirectory(t, alias, filepath.Dir(path))
		return filepath.Join(alias, filepath.Base(path))
	})
}
