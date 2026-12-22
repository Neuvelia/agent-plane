//go:build windows

package shell

import (
	"path/filepath"
	"strings"
)

// checkPathForm refuses UNC, verbatim, device, drive-relative and alternate
// data stream forms of a command path (F3.9 requirement 12).
func checkPathForm(path string) error { return windowsPathFormError(path) }

// sameCommandPath compares canonical command paths without regard to case, as
// Windows file systems do by default.
func sameCommandPath(a, b string) bool { return strings.EqualFold(a, b) }

// commandUnderCwd is the absolute path of a relative command under cwd.
// Windows resolves ".." lexically, so a cleaned join names the same file.
func commandUnderCwd(cwd, command string) (string, error) {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, command), nil
}
