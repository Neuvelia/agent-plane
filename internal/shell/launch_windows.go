//go:build windows

package shell

import (
	"path/filepath"
	"strings"
)

// canonicalCommandPath is the form the allowlist compares on Windows (F3.9
// requirement 12): the path with its symbolic links evaluated, refused when
// either form is UNC, verbatim, device, drive-relative or an alternate data
// stream. POSIX compares the looked-up path without evaluating links
// (launch_other.go, owner decision 2026-12-22 on #414).
func canonicalCommandPath(path string) (string, error) {
	if err := windowsPathFormError(path); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if err := windowsPathFormError(real); err != nil {
		return "", err
	}
	return real, nil
}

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
