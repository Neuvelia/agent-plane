// Package canonpath gives an existing path the one form that path checks
// compare (ADR-0082 section 2). Two names of the same directory have the same
// canonical path, so containment is a plain comparison of canonical paths.
package canonpath

import (
	"io/fs"
	"path/filepath"
)

// Resolve returns the canonical form of an existing absolute path. On Linux
// and macOS every symbolic link is resolved. On Windows junctions, 8.3 short
// names, letter case and substituted drives are resolved too; the result is a
// drive path (C:\dir) or, for a network share, a UNC path. Windows reports the
// case stored on disk, so an exact comparison also honours a directory that is
// case-sensitive. A missing path satisfies errors.Is(err, fs.ErrNotExist).
func Resolve(path string) (string, error) { return resolve(path) }

// IsLink reports whether an entry read without following links leads
// elsewhere. Windows reports a junction, which needs no privilege to create,
// as irregular and not as a symbolic link.
func IsLink(mode fs.FileMode) bool {
	return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// IsNetwork reports whether a canonical path is on a network share. A share can
// name a local directory (\\localhost\C$), so such a path cannot be compared
// with a drive path.
func IsNetwork(path string) bool {
	return len(filepath.VolumeName(path)) > len("C:")
}
