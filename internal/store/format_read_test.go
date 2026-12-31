package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadReplacedFileWaitsForABusyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), formatFile)
	waits := 0
	data, err := readReplacedFile(path, replaceRetry{
		transient: func(err error) bool { return errors.Is(err, os.ErrNotExist) },
		sleep: func(time.Duration) {
			waits++
			if err := os.WriteFile(path, []byte("content"), fileMode); err != nil {
				t.Fatal(err)
			}
		},
	})
	if err != nil || string(data) != "content" || waits != 1 {
		t.Fatalf("read %q after %d waits: %v", data, waits, err)
	}
}

func TestReadReplacedFileReportsAPermanentFailureAtOnce(t *testing.T) {
	_, err := readReplacedFile(filepath.Join(t.TempDir(), formatFile), replaceRetry{
		transient: func(error) bool { return false },
		sleep:     func(time.Duration) { t.Fatal("waited for a permanent failure") },
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want a missing file", err)
	}
}
