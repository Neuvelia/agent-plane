package hostprobe

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// errDanglingLink refuses a symbolic link whose target does not exist: where a
// write through it would land cannot be decided, so it is never called inside.
var errDanglingLink = errors.New("path holds a symbolic link to a missing target")

// Roots resolves policy scope roots on this machine (F3.9 requirement 5).
type Roots struct{}

// Resolve returns path as an absolute, clean path, relative paths taken from
// the process's working directory, with every symbolic link of its longest
// existing prefix resolved. Components that do not exist yet are appended
// unchanged, so a directory a node will create resolves to where it will be.
// A dangling link and any error other than a missing component are returned:
// the caller fails closed.
func (Roots) Resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	missing := ""
	for current := absolute; ; current = filepath.Dir(current) {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(resolved, missing), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(current) == current {
			return "", err
		}
		if _, err := os.Lstat(current); err == nil {
			return "", errDanglingLink
		}
		missing = filepath.Join(filepath.Base(current), missing)
	}
}
