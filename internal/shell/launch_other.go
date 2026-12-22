//go:build !windows

package shell

import (
	"os"
	"path/filepath"
)

// checkPathForm accepts every absolute POSIX path; the refused forms are
// Windows forms (F3.9 requirement 12).
func checkPathForm(string) error { return nil }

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
