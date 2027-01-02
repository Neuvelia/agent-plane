//go:build !windows

package privatedir

import "os"

// Mkdir creates path, private to the current user, and fails when it exists.
func Mkdir(path string) error { return os.Mkdir(path, mode) }

// MkdirAll creates path and its missing parents, private to the current user.
// A directory that exists is left unchanged.
func MkdirAll(path string) error { return os.MkdirAll(path, mode) }
