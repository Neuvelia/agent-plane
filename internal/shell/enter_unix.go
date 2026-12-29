//go:build unix

package shell

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// checkDirectory reports why a command could not start in directory, asked with
// the effective IDs before a confined start: in a namespace of its own the
// helper holds capabilities that would enter a directory the user cannot. An
// empty directory is the runner's own.
func checkDirectory(directory string) error {
	if directory == "" {
		return nil
	}
	if err := unix.Faccessat(unix.AT_FDCWD, directory, unix.X_OK, unix.AT_EACCESS); err != nil {
		return &fs.PathError{Op: "chdir", Path: directory, Err: err}
	}
	return nil
}
