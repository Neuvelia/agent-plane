package gitstate

import (
	"os"
	"path/filepath"
	"runtime"
)

// windowsOS is the runtime.GOOS of Windows.
const windowsOS = "windows"

// Environment is the controlled environment for a Git child process. Nothing
// is inherited. On Windows Git also needs SystemRoot, TEMP/TMP and its own
// directory on PATH. The "no config here" values do not rely on Git for
// Windows' own emulation of "/dev/null": GIT_CONFIG_GLOBAL is the platform null
// device (os.DevNull) and the directory-valued XDG_CONFIG_HOME is noGitDir.
//
// HOME is the user's home directory so that a `~/` path in the repository's
// own config (core.excludesFile, core.attributesFile, core.hooksPath,
// include.path) expands as in the user's shell; without it every Git command
// in such a repository fails (issue #253). HOME does not widen what Git reads:
// GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM still exclude the global and system
// config, and XDG_CONFIG_HOME=noGitDir keeps Git from applying the default
// per-user ignore and attributes files (`~/.config/git/ignore`, `attributes`),
// so the evidence follows the repository's rules only. When the home directory
// is unknown, HOME is left out as before.
//
// Git never contacts a remote: GIT_NO_LAZY_FETCH stops a partial clone from
// fetching a missing object, and GIT_ALLOW_PROTOCOL names no real transport,
// for Git versions that do not know the former. A command that needs a missing
// object fails instead (ADR-0073).
func Environment(gitPath string) []string {
	path := "PATH=/usr/bin:/bin"
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "XDG_CONFIG_HOME=" + noGitDir(gitPath), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C"}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		env = append(env, "HOME="+home)
	}
	if runtime.GOOS == windowsOS {
		path = "PATH=" + filepath.Dir(gitPath)
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"), "TEMP="+os.Getenv("TEMP"), "TMP="+os.Getenv("TMP"))
	}
	return append([]string{path}, env...)
}

// noGitDir is a path under which Git finds no config, ignore or attributes
// file and no hook: /dev/null on Unix. On Windows it is the absolute git
// executable, a regular file, because "NUL" there is the null device only as a
// whole name; as a path component it is a relative name that resolves inside the
// working directory (NUL/git/ignore, NUL/pre-commit), which a workspace could
// populate. gitPath is absolute (gitlocate guarantees it).
func noGitDir(gitPath string) string {
	if runtime.GOOS == windowsOS {
		return gitPath
	}
	return os.DevNull
}
