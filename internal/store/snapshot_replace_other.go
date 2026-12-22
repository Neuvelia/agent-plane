//go:build !windows

package store

// transientReplaceError is always false off Windows: a rename over an open file
// succeeds there, so a failure is real and is reported at once.
func transientReplaceError(error) bool { return false }
