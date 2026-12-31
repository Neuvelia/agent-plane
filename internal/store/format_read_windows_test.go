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
	// Share mode 0: every other open fails with a sharing violation.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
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
