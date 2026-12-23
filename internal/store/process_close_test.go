//go:build !windows

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Every write of a recordedRun fails the test if the run lock is free, so these
// tests also prove the order of the incomplete line and the release.
func TestLogFailureEndsTheRecordBeforeTheLockIsReleased(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	first := r.start(ProcessShell, "a", 4001)
	r.failLog()
	after := r.raw()
	if !strings.HasSuffix(after, `{"type":"incomplete","reason":"log_failed"}`+"\n") {
		t.Fatalf("record %q", after)
	}
	first.Ended()
	r.start(ProcessShell, "b", 4002) // the run goes on and starts processes
	if r.raw() != after {
		t.Fatalf("a line was written while the lock is free: %q", r.raw())
	}
	r.requireOneWarning("(log_failed)")
	if err := r.Close(); err == nil {
		t.Fatal("Close must report the latched log error")
	}
	if got := strings.TrimPrefix(r.raw(), after); got != `{"type":"closed"}`+"\n" {
		t.Fatalf("written at close: %q", got)
	}
	if held, err := runLockHeld(filepath.Join(r.store.Dir, runA, lockFile)); err != nil || held {
		t.Fatalf("the lock must be free after Close: held=%v err=%v", held, err)
	}
	r.requireOneWarning("(log_failed)")
}

func TestCloseAfterALogFailureRemovesTheRecordWhenNothingIsLeft(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.failLog()
	r.start(ProcessShell, "a", 4001).Ended()
	_ = r.Close()
	r.requireNoFile()
}

func TestLogFailureRetriesAMissingIncompleteLineAndWarnsOnce(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.file.fail = func([]byte) (int, error) { return 0, syscall.ENOSPC }
	r.start(ProcessShell, "a", 4001)
	r.file.fail = nil
	r.failLog()
	if got := r.segment(); got.Complete || strings.Count(r.raw(), "incomplete") != 1 {
		t.Fatalf("record %q", r.raw())
	}
	r.requireOneWarning("write_failed")
	_ = r.Close()
}

func TestLogFailureWhileNodesAreRecorded(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	begin := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-begin
			r.start(ProcessShell, "n", 5000+i)
		}()
	}
	close(begin)
	r.failLog()
	after := r.raw()
	wg.Wait()
	if r.raw() != after {
		t.Fatal("a line followed the release of the lock")
	}
	if !strings.HasSuffix(after, `"log_failed"}`+"\n") || strings.Count(after, "incomplete") != 1 {
		t.Fatalf("record %q", after)
	}
	r.requireOneWarning("log_failed")
	_ = r.Close()
}

func TestCloseAfterALogFailureLeavesTheRecordToAnotherHolder(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	pauses := 0
	r.processes.ops.relock = lockRetry{attempts: 3, pause: func() { pauses++ }}
	r.failLog()
	before := r.raw()
	other, err := acquireRunLock(filepath.Join(r.store.Dir, runA, lockFile), false)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if r.raw() != before || pauses != 2 {
		t.Fatalf("record %q after %d pauses", r.raw(), pauses)
	}
	if err := other.release(); err != nil {
		t.Fatal(err)
	}
}

func TestCloseAfterALogFailureWaitsForAMomentaryHolder(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.failLog()
	other, err := acquireRunLock(filepath.Join(r.store.Dir, runA, lockFile), false)
	if err != nil {
		t.Fatal(err)
	}
	r.processes.ops.relock = lockRetry{attempts: 3, pause: func() {
		if err := other.release(); err != nil {
			t.Error(err)
		}
	}}
	_ = r.Close()
	r.requireNoFile()
}

func TestCloseAfterALogFailureChecksTheFileAgainUnderTheLock(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.failLog()
	other, err := acquireRunLock(filepath.Join(r.store.Dir, runA, lockFile), false)
	if err != nil {
		t.Fatal(err)
	}
	r.processes.ops.relock = lockRetry{attempts: 3, pause: func() { // the holder replaces the file
		if err := errors.Join(os.Rename(r.path(), r.path()+".old"), os.WriteFile(r.path(), []byte("other"), 0o600), other.release()); err != nil {
			t.Error(err)
		}
	}}
	_ = r.Close()
	if r.raw() != "other" {
		t.Fatalf("record %q", r.raw())
	}
}

func TestReacquireNeverCreatesALockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), lockFile)
	if _, err := reacquireRunLock(path, lockRetry{attempts: 1}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a lock file was created: %v", err)
	}
}

// In a reopened run, closed would then end the segment of the runner before.
func TestRecordWithoutItsRunnerLineIsNeverClosed(t *testing.T) {
	r := newRecordedRun(t, Store{Dir: t.TempDir()})
	create := r.processes.ops.create
	r.processes.ops.create = func(path string) (processRecordFile, error) {
		file, err := create(path)
		r.file.fail = func([]byte) (int, error) {
			r.file.fail = nil
			return 9, syscall.ENOSPC
		}
		return file, err
	}
	r.append(started(runA, time.Now().UTC()))
	r.start(ProcessShell, "a", 4001)
	closeWriter(t, r.Writer)
	if got := r.segment(); got.Runner != nil || got.Closed || got.Complete {
		t.Fatalf("record %q", r.raw())
	}
	r.requireOneWarning("write_failed")
}

func TestCloseAfterALogFailureLeavesALaterSegmentAlone(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.failLog()
	f, err := os.OpenFile(r.path(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"runner","version":1,"pid":77}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	before := r.raw()
	_ = r.Close()
	if r.raw() != before {
		t.Fatalf("the record of another runner was changed: %q", r.raw())
	}
}

func TestCloseAfterALogFailureDoesNotBringBackARemovedRun(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	r.failLog()
	dir := filepath.Join(r.store.Dir, runA)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run directory: %v", err)
	}
}

func TestSecondWriterLeavesTheRecordOfTheFirst(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	r := startRecordedRun(t, s)
	r.start(ProcessShell, "a", 4001)
	before := r.raw()
	second := s.NewRecordingWriter(nil, &lockedBuffer{})
	if err := second.Append(started(runA, time.Now().UTC())); err == nil {
		t.Fatal("a second writer opened the run")
	}
	_ = second.Close()
	if r.raw() != before {
		t.Fatalf("record %q", r.raw())
	}
	closeWriter(t, r.Writer)
}

// syncDirFailure fails after the run directory was published.
type syncDirFailure struct {
	osFS
	dir string
}

func (f syncDirFailure) SyncDir(path string) error {
	if path == f.dir {
		return syscall.EIO
	}
	return f.osFS.SyncDir(path)
}

func TestRecordOfARunWhoseCreationFailedIsClosed(t *testing.T) {
	dir := t.TempDir()
	r := newRecordedRun(t, Store{Dir: dir, fs: syncDirFailure{dir: dir}})
	if err := r.Append(started(runA, time.Now().UTC())); err == nil {
		t.Fatal("the injected failure did not happen")
	}
	r.requireOneWarning("log_failed")
	r.start(ProcessShell, "a", 4001) // a CLI run goes on without its log
	_ = r.Close()
	if got := r.segment(); got.Complete || !got.Closed {
		t.Fatalf("record %q", r.raw())
	}
}

func TestCloseNeverFollowsOrRemovesAReplacedRecord(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	target := filepath.Join(t.TempDir(), "precious")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, r.path()); err != nil {
		t.Fatal(err)
	}
	closeWriter(t, r.Writer)
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("%q %v", data, err)
	}
	if _, err := os.Lstat(r.path()); err != nil {
		t.Fatalf("the record removed a file it did not create: %v", err)
	}
	if text := r.stderr.String(); strings.Count(text, "\n") != 1 || strings.Contains(text, r.store.Dir) {
		t.Fatalf("stderr %q", text)
	}
}

func TestRecordWarnsOnceEvenIfItsCloseFailsToo(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.file.fail = func([]byte) (int, error) { return 0, syscall.ENOSPC }
	r.start(ProcessShell, "a", 4001)
	if err := os.Remove(r.path()); err != nil {
		t.Fatal(err)
	}
	closeWriter(t, r.Writer)
	r.requireOneWarning("write_failed")
	r.requireNoFile()
}

func TestFailedClosedLineIsReported(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.start(ProcessShell, "a", 4001)
	r.file.fail = func([]byte) (int, error) { return 0, syscall.ENOSPC }
	closeWriter(t, r.Writer)
	if want := "warning: the process record of run " + runA + " could not be closed: no space left on device\n"; r.stderr.String() != want {
		t.Fatalf("stderr %q", r.stderr.String())
	}
}

func TestRecordThatCannotBeRemovedIsClosed(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.processes.ops.remove = func(string) error { return syscall.EACCES }
	closeWriter(t, r.Writer)
	if got := r.segment(); !got.Closed || !got.Complete {
		t.Fatalf("record %q", r.raw())
	}
}

func TestPruneDeletesTheRecordWithItsRun(t *testing.T) {
	target := filepath.Join(t.TempDir(), "precious")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	replace := func(r *recordedRun) {
		if err := os.Remove(r.path()); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, r.path()); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*recordedRun){"left by a process": func(*recordedRun) {}, "replaced by a symlink": replace} {
		t.Run(name, func(t *testing.T) {
			r := startRecordedRun(t, Store{Dir: t.TempDir()})
			r.start(ProcessShell, "a", 4001)
			r.append(finished(runA, 2, "succeeded", time.Now().UTC()))
			closeWriter(t, r.Writer)
			change(r)
			result, err := r.store.Prune(context.Background(), PrunePlan{Remove: []string{runA}})
			if err != nil || len(result.Removed) != 1 {
				t.Fatalf("%+v %v", result, err)
			}
			if _, err := os.Lstat(filepath.Join(r.store.Dir, runA)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("run directory: %v", err)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
				t.Fatalf("%q %v", data, err)
			}
		})
	}
}
