package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestRunIDsAndCheckRunSeeOnlyRunDirectories(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	write(t, s, runA, started(runA, time.Now().UTC()))
	for _, name := range []string{".creating-" + runA, "other"} {
		if err := os.Mkdir(filepath.Join(s.Dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := s.RunIDs(); err != nil || !reflect.DeepEqual(ids, []string{runA}) {
		t.Fatal(ids, err)
	}
	if err := s.CheckRun(runA); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckRun("00000000-0000-4000-8000-0000000000ff"); !errors.Is(err, ErrNoRun) {
		t.Fatal(err)
	}
	if ids, err := (Store{Dir: filepath.Join(s.Dir, "none")}).RunIDs(); err != nil || ids != nil {
		t.Fatal(ids, err)
	}
}

func TestStatusAndRunLockedReadWithoutWriting(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := s.NewWriter([]byte("schema_version: 0\n"))
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if locked, err := s.RunLocked(runA); err != nil || !locked {
		t.Fatal(locked, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if locked, err := s.RunLocked(runA); err != nil || locked {
		t.Fatal(locked, err)
	}
	if got := s.Status(runA); got != StatusInterrupted {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, runA, snapshotFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Status must not write a snapshot", err)
	}
}
