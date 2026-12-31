//go:build windows

package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestAFormatFileHeldByAnotherWriterOnWindowsOnlyDelaysTheRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), formatFile)
	if err := os.WriteFile(path, []byte("content"), fileMode); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// A rename holds the file with DELETE access, which os.Open does not share.
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	handle, err := windows.CreateFile(name, windows.DELETE, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	waits := 0
	data, err := readReplacedFile(path, replaceRetry{
		transient: transientReplaceError,
		sleep: func(time.Duration) {
			waits++
			if waits == 1 {
				_ = windows.CloseHandle(handle)
			}
		},
	})
	if waits == 0 {
		_ = windows.CloseHandle(handle)
	}
	if err != nil || string(data) != "content" || waits != 1 {
		t.Fatalf("read %q after %d waits: %v", data, waits, err)
	}
}
