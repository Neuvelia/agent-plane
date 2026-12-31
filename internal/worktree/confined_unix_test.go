//go:build !windows

package worktree

import (
	"os"
	"testing"
)

func linkDirectory(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
