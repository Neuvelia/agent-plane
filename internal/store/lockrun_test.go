package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// roadmap: F3.1-AC7
func TestLockRunKeepsOtherWritersOut(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := Store{Dir: t.TempDir()}
	if _, err := s.LockRun(id); !errors.Is(err, ErrNoRun) {
		t.Fatalf("a run that is not there: %v", err)
	}
	if err := os.Mkdir(filepath.Join(s.Dir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := s.LockRun(id)
	if errors.Is(err, ErrLockUnsupported) {
		t.Skip("no run locks on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	if held, err := s.RunLocked(id); err != nil || !held {
		t.Fatalf("held=%v %v", held, err)
	}
	if _, err := s.LockRun(id); !errors.Is(err, ErrRunLocked) {
		t.Fatalf("second lock: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	again, err := s.LockRun(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := again(); err != nil {
		t.Fatal(err)
	}
}
