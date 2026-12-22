//go:build windows

package shell

import "strings"

// checkPathForm refuses UNC, verbatim, device, drive-relative and alternate
// data stream forms of a command path (F3.9 requirement 12).
func checkPathForm(path string) error { return windowsPathFormError(path) }

// sameCommandPath compares canonical command paths without regard to case, as
// Windows file systems do by default.
func sameCommandPath(a, b string) bool { return strings.EqualFold(a, b) }
