package gitstate

import (
	"path/filepath"
	"runtime"
	"strings"
)

// ObservationArgs are the leading Git arguments for calls that observe a
// workspace. Without core.longpaths Git for Windows leaves an untracked file
// past MAX_PATH out of its listing and still exits 0, and Run discards the
// warning. Nothing is written to any Git config; other systems get none.
func ObservationArgs() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	return []string{"-c", "core.longpaths=true"}
}

// rewrittenByWin32 reports a path component that a plain Win32 path would
// resolve to something else than the file Git listed: a trailing dot or space
// is dropped and a device name opens the device.
func rewrittenByWin32(name string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	return strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || !filepath.IsLocal(name)
}
