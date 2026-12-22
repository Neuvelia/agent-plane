package shell

import (
	"errors"
	"strings"
)

// Windows path forms requirement 12 refuses for a checked command. The
// function is pure so every platform tests it; only launch_windows.go applies
// it to a launch.
var (
	errPathUNC           = errors.New(`UNC, verbatim (\\?\) and device (\\.\) paths are refused`)
	errPathDevice        = errors.New(`NT object paths (\??\) are refused`)
	errPathStream        = errors.New("alternate data stream paths are refused")
	errPathDriveRelative = errors.New("drive-relative paths are refused")
)

// windowsPathFormError returns why a Windows path form is refused, or nil for
// a plain drive-letter path such as C:\tools\go.exe.
func windowsPathFormError(path string) error {
	if isWindowsSeparatorPair(path) {
		return errPathUNC // \\server\share, \\?\..., \\.\...
	}
	if strings.HasPrefix(path, `\??\`) || strings.HasPrefix(path, `/??/`) {
		return errPathDevice
	}
	if len(path) >= 2 && path[1] == ':' {
		rest := path[2:]
		if rest == "" || !isWindowsSeparator(rest[0]) {
			return errPathDriveRelative
		}
		path = rest
	}
	if strings.Contains(path, ":") {
		return errPathStream
	}
	return nil
}

// isWindowsSeparatorPair reports a path that starts with two separators in any
// mix, the prefix of UNC, verbatim (\\?\) and device (\\.\) forms.
func isWindowsSeparatorPair(path string) bool {
	return len(path) >= 2 && isWindowsSeparator(path[0]) && isWindowsSeparator(path[1])
}

func isWindowsSeparator(c byte) bool { return c == '\\' || c == '/' }
