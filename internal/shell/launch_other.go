//go:build !windows

package shell

// checkPathForm accepts every absolute POSIX path; the refused forms are
// Windows forms (F3.9 requirement 12).
func checkPathForm(string) error { return nil }

// sameCommandPath compares canonical command paths exactly.
func sameCommandPath(a, b string) bool { return a == b }
