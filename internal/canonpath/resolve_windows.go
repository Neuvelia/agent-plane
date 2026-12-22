//go:build windows

package canonpath

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Bound by hand, as in internal/proctree: golang.org/x/sys/windows imports net,
// which the capability report must not depend on.
var procGetFinalPathNameByHandle = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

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
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	// Access 0 reads metadata only; backup semantics opens a directory.
	handle, err := syscall.CreateFile(name, 0, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = syscall.CloseHandle(handle) }() // metadata only: a close failure loses nothing
	buffer := make([]uint16, syscall.MAX_PATH)
	for {
		n, _, err := procGetFinalPathNameByHandle.Call(uintptr(handle), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), finalPathFlags)
		if n == 0 {
			return "", err
		}
		if int(n) < len(buffer) {
			return withoutPrefix(syscall.UTF16ToString(buffer[:n]))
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
