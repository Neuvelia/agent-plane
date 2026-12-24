//go:build !windows

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"agentplane/internal/proctree"
)

const bootNow = "boot-now"

// earlierRunner, begun and settled are lines of an earlier segment.
func earlierRunner(boot string) string {
	return `{"type":"runner","version":1,"boot_id":"` + boot + `","pid":10,"start_time":1}`
}

func begun(entry int) string {
	return fmt.Sprintf(`{"type":"starting","entry":%d,"kind":"shell","node_id":"n"}`, entry) + "\n" +
		fmt.Sprintf(`{"type":"started","entry":%d,"pid":%d,"start_time":2}`, entry, 100+entry)
}

func settled(entry int, by string) string {
	if by == "ended" {
		return fmt.Sprintf(`{"type":"ended","entry":%d}`, entry)
	}
	return fmt.Sprintf(`{"type":"resolved","entry":%d,"outcome":%q}`, entry, by)
}

func lines(l ...string) string { return strings.Join(l, "\n") + "\n" }

// resumedRecord is an interrupted run with an earlier record, reopened.
type resumedRecord struct {
	t      *testing.T
	store  Store
	held   *Reopening
	writer *DeferredWriter
	stderr *lockedBuffer
}

func reopenRecorded(t *testing.T, record string) *resumedRecord {
	t.Helper()
	s, _ := interrupted(t)
	if record != "" {
		if err := os.WriteFile(filepath.Join(s.Dir, runA, processesFile), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return reopenStored(t, s)
}

func reopenStored(t *testing.T, s Store) *resumedRecord {
	t.Helper()
	r := &resumedRecord{t: t, store: s, held: reopen(t, s), stderr: &lockedBuffer{}}
	r.writer = r.held.DeferredWriter()
	r.writer.RecordProcesses(r.stderr)
	ops := &r.writer.Processes().ops
	ops.runner = func() processLine {
		start := uint64(7)
		return processLine{Type: runnerLine, Version: ProcessRecordVersion, BootID: bootNow, PID: 4242, StartTime: &start}
	}
	t.Cleanup(func() { _ = r.writer.Close() })
	return r
}

func (r *resumedRecord) path(name string) string { return filepath.Join(r.store.Dir, runA, name) }

func (r *resumedRecord) raw() string {
	r.t.Helper()
	return readBytes(r.t, r.path(processesFile))
}

// resume appends run_resumed, sequence 3 for the first resume.
func (r *resumedRecord) resume(sequence uint64) {
	r.t.Helper()
	if err := r.writer.Append(resumed(runA, sequence)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *resumedRecord) close() {
	r.t.Helper()
	if err := r.writer.Close(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *resumedRecord) segments() []ProcessSegment {
	r.t.Helper()
	segments, err := r.store.ReadProcesses(runA)
	if err != nil {
		r.t.Fatal(err)
	}
	return segments
}

func (r *resumedRecord) start(pid int) proctree.RecordEntry {
	r.t.Helper()
	entry := r.writer.Processes().Recorder(ProcessShell, "n").Starting()
	entry.Started(proctree.Identity{PID: pid, Start: 3})
	return entry
}

func (r *resumedRecord) requireWarning(reason string) {
	r.t.Helper()
	r.writer.Processes().awaitNotice()
	if text := r.stderr.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, reason) || strings.Contains(text, r.store.Dir) {
		r.t.Fatalf("want one line with %q and no path, got %q", reason, text)
	}
}

func numbers(entries []ProcessEntry) (out []uint64) {
	for _, e := range entries {
		out = append(out, e.Number)
	}
	return out
}

// A resume that is refused or abandoned leaves both files as they were, a torn
// last line in either included.
func TestReopenedRecordIsUntouchedUntilTheFirstEvent(t *testing.T) {
	record := lines(earlierRunner(bootNow), begun(1)) + `{"type":"ended","ent`
	s, log := interrupted(t)
	appendBytes(t, log, `{"torn`)
	before := readBytes(t, log)
	path := filepath.Join(s.Dir, runA, processesFile)
	if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, disturb := range map[string]func(*resumedRecord){
		"abandoned":     func(*resumedRecord) {},
		"read":          func(r *resumedRecord) { r.requireSegments(1) },
		"refused event": func(r *resumedRecord) { _ = r.writer.Append(ready(runA, 3)) },
		"early process": func(r *resumedRecord) { r.writer.Processes().Recorder(ProcessShell, "n").Starting() },
	} {
		r := reopenStored(t, s)
		disturb(r)
		_ = r.writer.Close()
		if readBytes(t, path) != record || readBytes(t, log) != before {
			t.Fatalf("%s changed the run", name)
		}
	}
}

func (r *resumedRecord) requireSegments(want int) {
	r.t.Helper()
	segments, err := r.held.Processes()
	if err != nil || len(segments) != want {
		r.t.Fatalf("segments %+v, err %v", segments, err)
	}
}

func TestProcessesOfAReopenedRunAreReadUnderItsLockOnly(t *testing.T) {
	r := reopenRecorded(t, "")
	if _, err := r.held.Processes(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a run without a record: %v", err)
	}
	if err := r.writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.held.Processes(); !errors.Is(err, ErrReopeningClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

// orderedLog keeps what the record said when each event was written.
type orderedLog struct {
	logFile
	record string
	seen   []string
}

func (o *orderedLog) Write(data []byte) (int, error) {
	content, _ := os.ReadFile(o.record)
	o.seen = append(o.seen, string(content))
	return o.logFile.Write(data)
}

func TestRunnerLineOfAResumeIsWrittenBeforeRunResumed(t *testing.T) {
	s, _ := interrupted(t)
	w := proceed(t, s)
	w.RecordProcesses(nil)
	spy := &orderedLog{logFile: w.file, record: filepath.Join(s.Dir, runA, processesFile)}
	w.file = spy
	appendAll(t, w, resumed(runA, 3))
	if len(spy.seen) != 1 || !strings.HasPrefix(spy.seen[0], `{"type":"runner"`) {
		t.Fatalf("record when run_resumed was written: %q", spy.seen)
	}
}

func TestResumedRecordAppendsASegmentAfterATornLine(t *testing.T) {
	earlier := lines(earlierRunner(bootNow), begun(3))
	for name, torn := range map[string]struct {
		tail string
		next uint64
	}{
		"half a line":     {`{"type":"starting","entry":9,"ki`, 4},
		"a whole object":  {`{"type":"starting","entry":8,"kind":"shell","node_id":"n"}`, 9},
		"a damaged line":  {"{\"type\":\"started\",\"entry\":12,\"pid\":1}\n", 13},
		"an unknown kind": {"{\"type\":\"starting\",\"entry\":20,\"kind\":\"x\"}\n", 21},
		"no tail":         {"", 4},
	} {
		t.Run(name, func(t *testing.T) {
			r := reopenRecorded(t, earlier+torn.tail)
			r.resume(3)
			r.start(5000)
			segments := r.segments()
			last := segments[len(segments)-1]
			if !strings.HasPrefix(r.raw(), earlier+torn.tail) || last.Runner == nil || last.Runner.PID != 4242 {
				t.Fatalf("record %q", r.raw())
			}
			if got := numbers(last.Entries); !slices.Equal(got, []uint64{torn.next}) {
				t.Fatalf("entry numbers %v, want %d", got, torn.next)
			}
			if strings.Contains(r.raw(), "\n\n") {
				t.Fatalf("an empty line: %q", r.raw())
			}
		})
	}
}

func TestResumeWithoutARecordCreatesOne(t *testing.T) {
	r := reopenRecorded(t, "")
	r.resume(3)
	r.start(5000)
	info, err := os.Lstat(r.path(processesFile))
	if err != nil || info.Mode().Perm() != 0o600 || len(r.segments()) != 1 {
		t.Fatalf("record %v %v", info, err)
	}
}

// Whether the file goes at the end depends on every segment.
func TestCloseOfAResumedRunKeepsTheRecordWhileAnEarlierSegmentMayHaveLeftSomething(t *testing.T) {
	one := lines(earlierRunner(bootNow), begun(1))
	for name, c := range map[string]struct {
		record string
		keep   bool
	}{
		"open entry":          {one, true},
		"ended":               {one + lines(settled(1, "ended")), false},
		"resolved":            {one + lines(settled(1, "forced")), false},
		"leaked":              {one + lines(settled(1, "leaked")), true},
		"leaked, then forced": {one + lines(settled(1, "leaked"), settled(1, "forced")), false},
		"unidentified":        {lines(earlierRunner(bootNow), `{"type":"starting","entry":1,"kind":"git","node_id":"n"}`), true},
		"incomplete":          {lines(earlierRunner(bootNow), `{"type":"incomplete","reason":"log_failed"}`), true},
		"damaged line":        {lines(earlierRunner(bootNow), "garbage"), true},
		"torn line":           {lines(earlierRunner(bootNow)) + `{"ty`, true},
		"unknown version":     {lines(`{"type":"runner","version":9,"pid":10}`), true},
		"empty file":          {"\n", true},
		"another boot":        {lines(earlierRunner("boot-before"), begun(1)), false},
		"closed, open entry":  {one + lines(`{"type":"closed"}`), true},
	} {
		t.Run(name, func(t *testing.T) {
			r := reopenRecorded(t, c.record)
			r.resume(3)
			r.start(5000).Ended()
			r.close()
			_, err := os.Lstat(r.path(processesFile))
			if !c.keep {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the record stayed: %q", r.raw())
				}
				return
			}
			segments := r.segments()
			last := segments[len(segments)-1]
			if !last.Closed || last.Runner == nil || last.Runner.PID != 4242 {
				t.Fatalf("record %q", r.raw())
			}
		})
	}
}

// The second resume of a run whose first resume crashed: three segments, the
// middle one dead and without closed.
func TestSecondResumeAfterACrashAddsAThirdSegment(t *testing.T) {
	record := lines(earlierRunner(bootNow), begun(1), settled(1, "graceful"), earlierRunner(bootNow), begun(2))
	s, _ := interrupted(t)
	first := proceed(t, s)
	appendAll(t, first, resumed(runA, 3))
	closeWriter(t, first)
	if err := os.WriteFile(filepath.Join(s.Dir, runA, processesFile), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	r := reopenStored(t, s)
	r.resume(4)
	r.start(5000).Ended()
	r.close()
	segments := r.segments()
	if len(segments) != 3 || segments[1].Closed || !segments[2].Closed || !slices.Equal(numbers(segments[2].Entries), []uint64{3}) {
		t.Fatalf("segments %+v", segments)
	}
}

func TestLogFailureOfAResumedRunMarksItsOwnSegment(t *testing.T) {
	r := reopenRecorded(t, lines(earlierRunner(bootNow), begun(1), settled(1, "ended")))
	r.resume(3)
	r.start(5000)
	if err := r.writer.Append(ready("other", 4)); err == nil {
		t.Fatal("the log did not fail")
	}
	if held, err := runLockHeld(r.path(lockFile)); err != nil || held {
		t.Fatalf("the lock must be free: %v %v", held, err)
	}
	if segments := r.segments(); !segments[0].Complete || segments[1].Complete || segments[1].Closed {
		t.Fatalf("segments %+v", segments)
	}
	_ = r.writer.Close()
	if !r.segments()[1].Closed {
		t.Fatalf("record %q", r.raw())
	}
}

// padded is a record of exactly size bytes whose only entry is settled.
func padded(size int) string {
	head := lines(earlierRunner(bootNow))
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
		r := reopenRecorded(t, padded(maxProcessRecordBytes))
		r.resume(3)
		if _, err := os.Lstat(r.path(processesFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the record still reads as the earlier runner's")
		}
		r.requireWarning("size_cap")
		r.close()
	})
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

// A record that cannot be continued never fails the run, and never goes on
// reading as if the runner before were the last one.
func TestRecordThatCannotBeContinuedDoesNotFailTheResume(t *testing.T) {
	earlier := lines(earlierRunner(bootNow), begun(1), settled(1, "ended"))
	inject := func(failures, keep int) func(*resumedRecord) {
		return func(r *resumedRecord) {
			ops := &r.writer.Processes().ops
			appendTo := ops.appendTo
			ops.appendTo = func(dir string, read os.FileInfo) (processRecordFile, error) {
				f, err := appendTo(dir, read)
				return &failingAppend{processRecordFile: f, failures: failures, keep: keep}, err
			}
		}
	}
	for name, c := range map[string]struct {
		fault   func(*resumedRecord)
		removed bool
	}{
		"nothing can be written": {inject(9, 0), true},
		"one write fails":        {inject(1, 0), false},
		"one write is cut short": {inject(1, 5), false},
		"cannot be opened": {func(r *resumedRecord) {
			r.writer.Processes().ops.appendTo = func(string, os.FileInfo) (processRecordFile, error) { return nil, syscall.EACCES }
		}, true},
		"cannot be read": {func(r *resumedRecord) {
			r.writer.Processes().ops.read = func(string) ([]byte, os.FileInfo, error) { return nil, nil, syscall.EIO }
		}, true},
		"replaced after it was read": {func(r *resumedRecord) {
			read := r.writer.Processes().ops.read
			r.writer.Processes().ops.read = func(dir string) ([]byte, os.FileInfo, error) {
				data, info, err := read(dir)
				replaceRecord(r.t, r.path(processesFile), earlier)
				return data, info, err
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := reopenRecorded(t, earlier)
			c.fault(r)
			r.resume(3)
			r.start(5000)
			r.close()
			r.requireWarning("write_failed")
			_, err := os.Lstat(r.path(processesFile))
			if c.removed != errors.Is(err, os.ErrNotExist) {
				t.Fatalf("removed=%v: %v", c.removed, err)
			}
			if !c.removed && r.segments()[len(r.segments())-1].Runner != nil {
				t.Fatalf("segments %+v", r.segments())
			}
		})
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
