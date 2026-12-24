//go:build !windows

package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// A resumed runner that cannot join the record, or not fully (ADR-0083
// decision 1: it removes nothing).

// padded is a record of exactly size bytes with one entry that is still open.
func padded(size int) string {
	head := lines(earlierRunner(bootNow), begun(1))
	return head + strings.Repeat("x", size-len(head)-1) + "\n"
}

func TestResumeOfARecordThatEarlierSegmentsFilled(t *testing.T) {
	t.Run("entries stop", func(t *testing.T) {
		r := reopenRecorded(t, padded(maxProcessEntryBytes))
		r.resume(3)
		r.start(5000)
		last := r.segments()[1]
		if last.Runner == nil || last.Complete || len(last.Entries) != 0 {
			t.Fatalf("segment %+v", last)
		}
		r.requireWarning("size_cap")
		r.close()
		if !r.segments()[1].Closed {
			t.Fatal("not closed")
		}
	})
	// The runner does not fit: the file must not read as if the runner before
	// were the last one.
	t.Run("no room for the runner", func(t *testing.T) {
		r := reopenRecorded(t, padded(maxProcessLineBytes))
		r.resume(3)
		r.close()
		segments := r.segments()
		if len(segments) != 2 || segments[1].Runner != nil || segments[1].Closed || len(r.raw()) > maxProcessRecordBytes {
			t.Fatalf("segments %+v", segments)
		}
		r.requireWarning("size_cap")
	})
	t.Run("not even for that", func(t *testing.T) {
		record := padded(maxProcessRecordBytes)
		r := reopenRecorded(t, record)
		r.resume(3)
		r.start(5000).Ended()
		r.close()
		r.requireLeftAlone(record, "size_cap")
	})
}

// requireLeftAlone requires the record to be as the earlier runner wrote it,
// with what it listed still reported, and one line that says so.
func (r *resumedRecord) requireLeftAlone(record, reason string) {
	r.t.Helper()
	r.requireWarning(reason)
	if text := r.stderr.String(); !strings.Contains(text, "was left as it is") || !strings.Contains(text, "does not show this runner") {
		r.t.Fatalf("warning %q", text)
	}
	if r.raw() != record {
		r.t.Fatalf("the record changed: %d bytes, was %d", len(r.raw()), len(record))
	}
	if segments := r.segments(); len(segments) != 1 || !slices.Equal(numbers(segments[0].Entries), []uint64{1}) {
		r.t.Fatalf("segments %+v", segments)
	}
}

// failingAppend fails its first failures writes, after keeping some bytes.
type failingAppend struct {
	processRecordFile
	failures, keep int
}

func (f *failingAppend) Write(data []byte) (int, error) {
	if f.failures == 0 {
		return f.processRecordFile.Write(data)
	}
	f.failures--
	n, err := f.processRecordFile.Write(data[:f.keep])
	return n, errors.Join(err, syscall.ENOSPC)
}

// wrapAppend makes the record the resumed writer appends to fail as
// failingAppend does.
func wrapAppend(failures, keep int) func(*resumedRecord) {
	return func(r *resumedRecord) {
		ops := &r.writer.Processes().ops
		appendTo := ops.appendTo
		ops.appendTo = func(dir string, read os.FileInfo) (processRecordFile, error) {
			f, err := appendTo(dir, read)
			return &failingAppend{processRecordFile: f, failures: failures, keep: keep}, err
		}
	}
}

// A runner line that cannot be written whole still leaves a bare one, which
// reads as a runner that cannot be verified; the file stays.
func TestBareRunnerLineStandsInForARunnerLineThatFailed(t *testing.T) {
	earlier := lines(earlierRunner(bootNow), begun(1), settled(1, "ended"))
	for name, keep := range map[string]int{"one write fails": 0, "one write is cut short": 5} {
		t.Run(name, func(t *testing.T) {
			r := reopenRecorded(t, earlier)
			wrapAppend(1, keep)(r)
			r.resume(3)
			r.start(5000).Ended()
			r.close()
			r.requireWarning("write_failed")
			segments := r.segments()
			if last := segments[len(segments)-1]; len(segments) != 2 || last.Runner != nil || last.Closed || !strings.HasPrefix(r.raw(), earlier) {
				t.Fatalf("record %q", r.raw())
			}
		})
	}
}

// A runner that cannot join the record removes nothing and writes nothing, and
// the resume goes on.
func TestRecordThatCannotBeJoinedIsLeftAsItIs(t *testing.T) {
	open := lines(earlierRunner(bootNow), begun(1))
	// Settled, so that only the failure to join keeps the file.
	ended := open + lines(settled(1, "ended"))
	for name, fault := range map[string]func(*resumedRecord){
		"nothing can be written": wrapAppend(99, 0),
		"cannot be opened": func(r *resumedRecord) {
			r.writer.Processes().ops.appendTo = func(string, os.FileInfo) (processRecordFile, error) { return nil, syscall.EACCES }
		},
		"cannot be read": func(r *resumedRecord) {
			r.writer.Processes().ops.read = func(string) ([]byte, os.FileInfo, error) { return nil, nil, syscall.EIO }
		},
		"replaced after it was read": func(r *resumedRecord) {
			read := r.writer.Processes().ops.read
			r.writer.Processes().ops.read = func(dir string) ([]byte, os.FileInfo, error) {
				data, info, err := read(dir)
				replaceRecord(r.t, r.path(processesFile), r.raw())
				return data, info, err
			}
		},
	} {
		for _, record := range []string{open, ended} {
			t.Run(name, func(t *testing.T) {
				r := reopenRecorded(t, record)
				fault(r)
				r.resume(3)
				r.start(5000).Ended()
				r.close()
				r.requireWarning("write_failed")
				if r.raw() != record || !strings.Contains(r.stderr.String(), "was left as it is") {
					t.Fatalf("record %q, warning %q", r.raw(), r.stderr)
				}
			})
		}
	}
}

// fullLog is a log on a full disk.
type fullLog struct{ logFile }

func (fullLog) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

// On a full disk run_resumed fails with the runner line, so nothing starts and
// both files stay.
func TestResumeOnAFullDiskChangesNeitherFile(t *testing.T) {
	record := lines(earlierRunner(bootNow), begun(1))
	s, log := interrupted(t)
	path := filepath.Join(s.Dir, runA, processesFile)
	if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	events := readBytes(t, log)
	w := proceed(t, s)
	w.RecordProcesses(nil)
	wrapWriterAppend(w, 99)
	w.file = fullLog{w.file}
	if err := w.Append(resumed(runA, 3)); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("run_resumed: %v", err)
	}
	_ = w.Close()
	if readBytes(t, path) != record || readBytes(t, log) != events {
		t.Fatalf("changed: record %q", readBytes(t, path))
	}
}

func wrapWriterAppend(w *Writer, failures int) {
	ops := &w.Processes().ops
	appendTo := ops.appendTo
	ops.appendTo = func(dir string, read os.FileInfo) (processRecordFile, error) {
		f, err := appendTo(dir, read)
		return &failingAppend{processRecordFile: f, failures: failures}, err
	}
}

func TestResumeThatCannotNumberItsEntriesRecordsNone(t *testing.T) {
	earlier := lines(earlierRunner(bootNow), `{"type":"starting","entry":18446744073709551615,"kind":"shell","node_id":"n"}`)
	r := reopenRecorded(t, earlier)
	r.resume(3)
	r.start(5000).Ended()
	r.close()
	r.requireWarning("write_failed")
	segments := r.segments()
	if len(segments) != 2 {
		t.Fatalf("record %q", r.raw())
	}
	if last := segments[1]; last.Runner == nil || last.Complete || !last.Closed || len(last.Entries) != 0 {
		t.Fatalf("segment %+v", last)
	}
}

// Close without a first event still waits for the line of the record, without
// the run lock.
func TestCloseOfADeferredWriterThatNeverAppendedWaitsForTheWarning(t *testing.T) {
	r := reopenRecorded(t, "")
	var lockFree []bool
	ops := &r.writer.Processes().ops
	wait := ops.wait
	ops.wait = func(written <-chan struct{}) {
		held, err := runLockHeld(r.path(lockFile))
		lockFree = append(lockFree, err == nil && !held)
		wait(written)
	}
	r.writer.Processes().Recorder(ProcessShell, "n").Starting() // too early
	r.close()
	if !slices.Equal(lockFree, []bool{true}) || !strings.Contains(r.stderr.String(), "is incomplete") {
		t.Fatalf("waits %v, warning %q", lockFree, r.stderr)
	}
}

func replaceRecord(t *testing.T, path, content string) {
	t.Helper()
	if err := errors.Join(os.WriteFile(path+".new", []byte(content), 0o600), os.Rename(path+".new", path)); err != nil {
		t.Fatal(err)
	}
}

func TestResumeLeavesAnUnsafeRecordAlone(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, plant := range map[string]func(string) error{
		"symlink":   func(path string) error { return os.Symlink(target, path) },
		"directory": func(path string) error { return os.Mkdir(path, 0o700) },
		"oversized": func(path string) error {
			return errors.Join(os.WriteFile(path, nil, 0o600), os.Truncate(path, maxProcessRecordBytes+1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := reopenRecorded(t, "")
			if err := plant(r.path(processesFile)); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(r.path(processesFile))
			r.resume(3)
			r.start(5000)
			r.close()
			after, err := os.Lstat(r.path(processesFile))
			if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || readBytes(t, target) != "keep" {
				t.Fatalf("changed: %v", err)
			}
			r.requireWarning("write_failed")
		})
	}
}
