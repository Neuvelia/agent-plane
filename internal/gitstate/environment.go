package gitstate

import (
	"os"
	"path/filepath"
	"runtime"
)

// Environment is the controlled environment for a Git child process. Nothing
// is inherited. On Windows Git also needs SystemRoot, TEMP/TMP and its own
// directory on PATH; "/dev/null" config paths rely on Git for Windows mapping
// them to NUL, which is not yet verified on a Windows runner.
//
// HOME is the user's home directory so that a `~/` path in the repository's
// own config (core.excludesFile, core.attributesFile, core.hooksPath,
// include.path) expands as in the user's shell; without it every Git command
// in such a repository fails (issue #253). HOME does not widen what Git reads:
// GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM still exclude the global and system
// config, and XDG_CONFIG_HOME=/dev/null keeps Git from applying the default
// per-user ignore and attributes files (`~/.config/git/ignore`, `attributes`),
// so the evidence follows the repository's rules only. When the home directory
// is unknown, HOME is left out as before.
func Environment(gitPath string) []string {
	path := "PATH=/usr/bin:/bin"
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "XDG_CONFIG_HOME=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		env = append(env, "HOME="+home)
	}
	if runtime.GOOS == "windows" {
		path = "PATH=" + filepath.Dir(gitPath)
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"), "TEMP="+os.Getenv("TEMP"), "TMP="+os.Getenv("TMP"))
	}
	return append([]string{path}, env...)
}
