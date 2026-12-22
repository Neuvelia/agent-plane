package worktree

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// comparableMount folds letter case: the kernel reports the case stored on disk
// and a worktree root keeps the case the user typed. On a case-sensitive volume
// this can only refuse too much.
func comparableMount(path string) string { return strings.ToLower(path) }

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
			return nil, errors.New("the mount table is empty")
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
