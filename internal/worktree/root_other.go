//go:build !windows

package worktree

import (
	"fmt"
	"os"
)

// DefaultRootLeaf is the last element of the default worktree root.
const DefaultRootLeaf = "worktrees"

// maxPathUnits is 0: these systems have no path limit that preflight checks.
const maxPathUnits = 0

func directoryName(runID, nodeRunID string) string { return longDirectoryName(runID, nodeRunID) }

func createRoot(root string) error { return os.MkdirAll(root, 0o700) }

func makePrivateRoot(root string) error { return os.Mkdir(root, 0o700) }

// verifyPrivate refuses a root that group or others can access.
func verifyPrivate(_ string, info os.FileInfo) error {
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fail(CodeWorktreeRoot, fmt.Sprintf("worktree root permissions %o expose it to other users; run chmod 700 on it", perm), nil)
	}
	return nil
}

// verifyVolume only restricts volumes on Windows (ADR-0082 §5).
func verifyVolume(_ string) error { return nil }
