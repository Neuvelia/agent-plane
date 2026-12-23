//go:build !windows

package shell

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// errCommandPathDotDot refuses to compare a command path that holds a ".."
// element: the kernel resolves ".." after following a symbolic link, so a
// lexical clean could name a different file than the one launched.
var errCommandPathDotDot = errors.New(`a command path with a ".." element is not compared with the allowlist`)

// canonicalCommandPath is the form the allowlist compares on POSIX: the
// absolute path the lookup found, with no symbolic link evaluated, so each
// alias of a multi-call binary (busybox-style links) is its own entry and an
// alias that is not listed is refused (owner decision 2026-12-22 on #414,
// decision 1 = A). Removing "." elements and repeated separators never changes
// the file named; a path with a ".." element matches nothing (fail closed).
func canonicalCommandPath(path string) (string, error) {
	if slices.Contains(strings.Split(path, "/"), "..") {
		return "", errCommandPathDotDot
	}
	return filepath.Clean(path), nil
}

// sameCommandPath compares canonical command paths exactly.
func sameCommandPath(a, b string) bool { return a == b }

// commandUnderCwd is the absolute path of a relative command under cwd, built
// without lexical cleaning: the kernel resolves ".." after following a
// symbolic link, as it did when the child was started with cmd.Dir and the
// relative command before T5.
func commandUnderCwd(cwd, command string) (string, error) {
	separator := string(os.PathSeparator)
	dir := cwd
	if !filepath.IsAbs(dir) {
		runnerDir, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = runnerDir + separator + cwd
	}
	return dir + separator + command, nil
}
