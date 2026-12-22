//go:build !linux && !darwin

package worktree

func comparableMount(path string) string { return path }

// readMountPoints reports no mounts: this platform has no check. Windows
// junctions and mounted volumes are the subject of ADR-0082.
func readMountPoints() ([]string, error) { return nil, nil }
