//go:build windows

package canonpath

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// finalPathFlags is FILE_NAME_NORMALIZED | VOLUME_NAME_DOS.
const finalPathFlags = 0

var errNoDrivePath = errors.New("the path has no drive or share name")

// resolve asks Windows for the final path of an opened handle:
// filepath.EvalSymlinks fails on a path through a junction since Go 1.23.
func resolve(path string) (string, error) {
	final, err := finalPath(path)
	if err != nil {
		return "", &fs.PathError{Op: "resolve", Path: path, Err: err}
	}
	return final, nil
}

func finalPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// Access 0 reads metadata only; backup semantics opens a directory.
	handle, err := windows.CreateFile(name, 0, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(handle) }() // metadata only: a close failure loses nothing
	buffer := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), finalPathFlags)
		if err != nil {
			return "", err
		}
		if int(n) < len(buffer) {
			return withoutPrefix(windows.UTF16ToString(buffer[:n]))
		}
		buffer = make([]uint16, n+1) // n is the size the path needs
	}
}

// withoutPrefix turns \\?\C:\dir into C:\dir and \\?\UNC\server\share into
// \\server\share, and refuses any other form, such as a volume GUID.
func withoutPrefix(final string) (string, error) {
	const extended, unc = `\\?\`, `\\?\UNC\`
	if rest, ok := strings.CutPrefix(final, unc); ok {
		return `\\` + rest, nil
	}
	rest, ok := strings.CutPrefix(final, extended)
	if !ok || len(filepath.VolumeName(rest)) != len("C:") {
		return "", errNoDrivePath
	}
	return rest, nil
}
