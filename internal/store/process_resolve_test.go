//go:build linux || darwin

package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const resolvableRecord = `{"type":"runner","version":1,"pid":10,"start_time":1}
{"type":"starting","entry":1,"kind":"shell","node_id":"a"}
{"type":"started","entry":1,"pid":200,"start_time":2}
`

// resolvable is a run directory whose record is content.
func resolvable(t *testing.T, content string) (Store, string) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	dir := filepath.Join(s.Dir, runA)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, processesFile)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func lockAndRead(t *testing.T, s Store) *LockedRecord {
	t.Helper()
	locked, err := s.LockProcessRecord(runA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = locked.Close() })
	if _, err := locked.Segments(); err != nil {
		t.Fatal(err)
	}
	return locked
}

func outcomes(t *testing.T, s Store) []ProcessOutcome {
	t.Helper()
	segments, err := s.ReadProcesses(runA)
	if err != nil {
		t.Fatal(err)
	}
	var got []ProcessOutcome
	for _, segment := range segments {
		for _, e := range segment.Entries {
			got = append(got, e.Resolved)
		}
	}
	return got
}

func TestResolveAppendsOneLineOfItsOwn(t *testing.T) {
	const line = `{"type":"resolved","entry":1,"outcome":"forced"}` + "\n"
	const torn = `{"type":"ende`
	// After a torn line the resolved line must not join it.
	for name, tc := range map[string]struct{ content, want string }{
		"whole": {resolvableRecord, resolvableRecord + line},
		"torn":  {resolvableRecord + torn, resolvableRecord + torn + "\n" + line},
	} {
		s, path := resolvable(t, tc.content)
		if err := lockAndRead(t, s).Resolve(1, ProcessForced); err != nil {
			t.Fatal(name, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != tc.want {
			t.Fatalf("%s: %q %v, want %q", name, data, err, tc.want)
		}
		if got := outcomes(t, s); !slices.Equal(got, []ProcessOutcome{ProcessForced}) {
			t.Fatalf("%s: outcomes %q", name, got)
		}
	}
}

func TestTheLastResolvedLineOfAnEntryWins(t *testing.T) {
	s, _ := resolvable(t, resolvableRecord)
	locked := lockAndRead(t, s)
	for _, outcome := range []ProcessOutcome{ProcessLeaked, ProcessForced} {
		if err := locked.Resolve(1, outcome); err != nil {
			t.Fatal(err)
		}
	}
	if got := outcomes(t, s); !slices.Equal(got, []ProcessOutcome{ProcessForced}) {
		t.Fatalf("outcomes %q", got)
	}
}

func TestResolveWritesOnlyToTheFileThatWasRead(t *testing.T) {
	for name, replace := range map[string]func(t *testing.T, path, other string) error{
		"another file": func(_ *testing.T, path, other string) error { return os.Rename(other, path) },
		"a symlink": func(_ *testing.T, path, other string) error {
			return errors.Join(os.Remove(path), os.Symlink(other, path))
		},
		"a link to the moved original": func(_ *testing.T, path, other string) error {
			return errors.Join(os.Rename(path, other), os.Symlink(other, path))
		},
		"removed": func(_ *testing.T, path, _ string) error { return os.Remove(path) },
	} {
		s, path := resolvable(t, resolvableRecord)
		other := filepath.Join(t.TempDir(), "other")
		if err := os.WriteFile(other, []byte(resolvableRecord), 0o600); err != nil {
			t.Fatal(err)
		}
		locked := lockAndRead(t, s)
		if err := replace(t, path, other); err != nil {
			t.Fatal(err)
		}
		if err := locked.Resolve(1, ProcessForced); err == nil {
			t.Errorf("%s: resolved", name)
		}
		if data, err := os.ReadFile(other); err == nil && string(data) != resolvableRecord {
			t.Errorf("%s: the other file was written: %q", name, data)
		}
	}
}

func TestResolveStaysWithinTheSizeLimit(t *testing.T) {
	full := resolvableRecord + string(bytes.Repeat([]byte("x"), maxProcessRecordBytes-len(resolvableRecord)-10)) + "\n"
	s, path := resolvable(t, full)
	if err := lockAndRead(t, s).Resolve(1, ProcessForced); !errors.Is(err, errProcessRecordFull) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != len(full) {
		t.Fatalf("length %d, %v", len(data), err)
	}
}

func TestLockProcessRecordExcludesWritersAndOtherCommands(t *testing.T) {
	s, _ := resolvable(t, resolvableRecord)
	s.lockPause = func(time.Duration) {}
	first := lockAndRead(t, s)
	if _, err := s.LockProcessRecord(runA); !errors.Is(err, ErrRunLocked) {
		t.Fatalf("second lock: %v", err)
	}
	if held, err := s.RunLocked(runA); err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}
	if err := errors.Join(first.Close(), first.Close()); err != nil {
		t.Fatal(err)
	}
	if err := first.Resolve(1, ProcessForced); err == nil {
		t.Fatal("resolved without the lock")
	}
	lockAndRead(t, s)
}

func TestLockProcessRecordCreatesNothingForAnUnknownRun(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "store")}
	if _, err := s.LockProcessRecord(runA); !errors.Is(err, ErrNoRun) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("something was created: %v", err)
	}
}
