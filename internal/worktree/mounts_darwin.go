package worktree

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// mountedIn reports whether point is root or lies below it. The kernel reports a
// path as stored on disk, while root keeps the letter case and the Unicode form
// the user typed, so a plain comparison of the parents could miss a mount. The
// name of root itself is ASCII and holds the random run and node run IDs, so any
// path with that component counts. That can only refuse too much.
func mountedIn(root, point string) bool {
	root, point = strings.ToLower(root), strings.ToLower(point)
	return within(root, point) || slices.Contains(strings.Split(point, "/"), filepath.Base(root))
}

// readMountPoints lists the mounted file systems. It asks for cached entries
// (MNT_NOWAIT), so an unreachable network share cannot block the cleanup.
func readMountPoints() ([]string, error) {
	const attempts = 5 // the table can grow between counting and reading
	for range attempts {
		count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
		if err != nil {
			return nil, err
		}
		table := make([]unix.Statfs_t, count+8)
		read, err := unix.Getfsstat(table, unix.MNT_NOWAIT)
		if err != nil {
			return nil, err
		}
		if read == 0 {
			return nil, errMountEmpty
		}
		if read < len(table) { // a full buffer may have been cut off
			return mountNames(table[:read]), nil
		}
	}
	return nil, errors.New("the mount table keeps growing")
}

func mountNames(table []unix.Statfs_t) []string {
	points := make([]string, len(table))
	for i := range table {
		points[i] = unix.ByteSliceToString(table[i].Mntonname[:])
	}
	return points
}
