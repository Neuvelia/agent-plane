//go:build linux || darwin

package store

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A FIFO or a symlink in place of run.lock is an error at once. A blocking open
// would hang until the test timeout.
func TestRunLockedRefusesAnythingButARegularFile(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	path := filepath.Join(s.Dir, runA, lockFile)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if held, err := s.RunLocked(runA); held || err != nil {
		t.Fatal("a missing lock is free", held, err)
	}
	plain := filepath.Join(s.Dir, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, create := range map[string]func() error{
		"fifo":    func() error { return syscall.Mkfifo(path, 0o600) },
		"symlink": func() error { return os.Symlink(plain, path) },
	} {
		if err := create(); err != nil {
			t.Fatal(name, err)
		}
		if held, err := s.RunLocked(runA); held || err == nil {
			t.Fatal(name, held, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
