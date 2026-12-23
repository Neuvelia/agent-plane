//go:build !linux && !darwin

package worktree

func mountedIn(root, point string) bool { return within(root, point) }

// readMountPoints reports no mounts: this platform has no check. Windows
// junctions and mounted volumes are the subject of ADR-0082.
func readMountPoints() ([]string, error) { return nil, nil }
