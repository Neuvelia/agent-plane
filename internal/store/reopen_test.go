package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentplane/internal/domain/events"
)

var reopenAt = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

func resumed(run string, seq uint64) events.Event {
	return ev(run, seq, events.RunResumed, events.RunResumedPayload{
		RuntimeVersion: "v2", Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{},
	}, reopenAt)
}

func ready(run string, seq uint64) events.Event {
	e := ev(run, seq, events.NodeReady, events.NodeReadyPayload{}, reopenAt)
	e.NodeID, e.NodeRunID = "n", "nr"
	return e
}

// interrupted writes a two-event run with no terminal event and returns the
// store and the path of its log.
func interrupted(t *testing.T) (Store, string) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	write(t, s, runA, started(runA, reopenAt), ready(runA, 2))
	return s, filepath.Join(s.Dir, runA, eventsFile)
}

func appendBytes(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func reopen(t *testing.T, s Store) *Reopening {
	t.Helper()
	r, err := s.Reopen(runA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func proceed(t *testing.T, s Store) *Writer {
	t.Helper()
	w, err := reopen(t, s).Proceed()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if w.err == nil {
			closeWriter(t, w)
		} else if err := w.Close(); !errors.Is(err, w.err) {
			t.Error(err)
		}
	})
	return w
}

func appendAll(t *testing.T, w *Writer, evs ...events.Event) {
	t.Helper()
	for _, e := range evs {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
}

// asReader is the writer's summary as a reader of a dead run derives it.
func asReader(summary Summary) Summary {
	if summary.Status == "" {
		summary.Status, summary.InterruptedAtSequence = StatusInterrupted, summary.LastSequence
	}
	return summary
}

func assertReadEquals(t *testing.T, s Store, want Summary) {
	t.Helper()
	rec, err := s.Read(runA)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(rec.Summary)
	expected, _ := json.Marshal(want)
	if string(got) != string(expected) {
		t.Fatalf("read\n%s\nwriter\n%s", got, expected)
	}
}

// The torn tail is every byte after the last newline, whatever it holds.
func TestResumeRemovesTornTailAfterPreconditions(t *testing.T) {
	whole, err := json.Marshal(ready(runA, 3))
	if err != nil {
		t.Fatal(err)
	}
	for name, tail := range map[string]string{
		"cut event": `{"event_schema_version":22,"type":"node_rea`, "complete event without newline": string(whole),
		"whitespace only": " \t ", "multibyte cut": "{\"x\":\"\xc5", "none": "",
	} {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			durable := readBytes(t, path)
			appendBytes(t, path, tail)
			r := reopen(t, s)
			if got := r.Record.Summary; got.Status != StatusInterrupted || got.InterruptedAtSequence != 2 || got.EventCount != 2 || got.Truncated != (tail != "" && name != "whitespace only") {
				t.Fatalf("record: %+v", got)
			}
			if readBytes(t, path) != durable+tail {
				t.Fatal("Reopen wrote to the log")
			}
			w, err := r.Proceed()
			if err != nil {
				t.Fatal(err)
			}
			if readBytes(t, path) != durable || w.logBytes != int64(len(durable)) {
				t.Fatalf("tail not removed exactly: %d bytes", w.logBytes)
			}
			if w.summary.Truncated || w.summary.InterruptedAtSequence != 0 {
				t.Fatalf("carried summary: %+v", w.summary)
			}
			appendAll(t, w, resumed(runA, 3))
			closeWriter(t, w)
			rec, err := s.Read(runA)
			if err != nil || rec.Summary.Truncated || rec.Summary.EventCount != 3 {
				t.Fatalf("%v %+v", err, rec.Summary)
			}
		})
	}
}

func TestRefusedResumeKeepsTornTail(t *testing.T) {
	s, path := interrupted(t)
	appendBytes(t, path, `{"torn`)
	before := readBytes(t, path)
	r := reopen(t, s)
	// The caller's own precondition fails: it closes without proceeding.
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if readBytes(t, path) != before {
		t.Fatal("a refused resume changed the log")
	}
	if _, err := r.Proceed(); err == nil {
		t.Fatal("Proceed after Close succeeded")
	}
	proceed(t, s) // the lock was released
}

func TestCrashAfterTailRemovalCanBeReopened(t *testing.T) {
	s, path := interrupted(t)
	appendBytes(t, path, `{"torn`)
	closeWriter(t, proceed(t, s)) // dies before run_resumed
	rec := reopen(t, s).Record
	if rec.Summary.Truncated || rec.Summary.EventCount != 2 || rec.Summary.ResumeCount != 0 {
		t.Fatalf("%+v", rec.Summary)
	}
}

func TestReopenedRunReplaysToLiveState(t *testing.T) {
	s, _ := interrupted(t)
	w := proceed(t, s)
	// Gaps are valid: omitted progress keeps its sequence.
	appendAll(t, w, resumed(runA, 3), ready(runA, 9))
	rec, err := s.Read(runA)
	if err != nil || rec.Summary.Status != StatusRunning {
		t.Fatalf("a reopened run is live: %v %+v", err, rec.Summary)
	}
	appendAll(t, w, finished(runA, 10, "succeeded", reopenAt))
	if err := w.SnapshotError(); err != nil {
		t.Fatal(err)
	}
	closeWriter(t, w)
	assertReadEquals(t, s, w.summary)
	snapshot, ok := s.trustedSnapshot(runA)
	if !ok || snapshot.ResumeCount != 1 || snapshot.EventCount != 5 {
		t.Fatalf("snapshot: %v %+v", ok, snapshot)
	}
}

func TestSecondInterruptionAndReopen(t *testing.T) {
	s, path := interrupted(t)
	first := proceed(t, s)
	appendAll(t, first, resumed(runA, 3), ready(runA, 4))
	closeWriter(t, first)
	assertReadEquals(t, s, asReader(first.summary))
	appendBytes(t, path, `{"torn again`)
	second := proceed(t, s)
	if err := second.Append(ready(runA, 5)); err == nil {
		t.Fatal("the second process segment must start with run_resumed too")
	}
	closeSecond := second.Close()
	if closeSecond == nil {
		t.Fatal("Close must report the latched refusal")
	}
	third := proceed(t, s)
	appendAll(t, third, resumed(runA, 5), ready(runA, 6))
	closeWriter(t, third)
	if third.summary.ResumeCount != 2 || third.summary.RuntimeVersion != first.summary.RuntimeVersion {
		t.Fatalf("%+v", third.summary)
	}
	assertReadEquals(t, s, asReader(third.summary))
}

func TestReopenedWriterRefusesEventsThatDoNotContinueTheLog(t *testing.T) {
	cases := map[string]struct {
		before []events.Event
		bad    events.Event
	}{
		"first is not run_resumed": {bad: ready(runA, 3)},
		"another run":              {bad: resumed(runB, 3)},
		"sequence repeated":        {bad: resumed(runA, 2)},
		"sequence lower":           {bad: resumed(runA, 1)},
		"later event repeats":      {before: []events.Event{resumed(runA, 3)}, bad: ready(runA, 3)},
		"later event of other run": {before: []events.Event{resumed(runA, 3)}, bad: ready(runB, 4)},
		"after run_finished":       {before: []events.Event{resumed(runA, 3), finished(runA, 4, "failed", reopenAt)}, bad: ready(runA, 5)},
		"second run_resumed":       {before: []events.Event{resumed(runA, 3)}, bad: resumed(runA, 4)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			w := proceed(t, s)
			appendAll(t, w, tc.before...)
			before := readBytes(t, path)
			err := w.Append(tc.bad)
			if err == nil || readBytes(t, path) != before {
				t.Fatalf("refusal must write nothing: %v", err)
			}
			if again := w.Append(resumed(runA, 20)); !errors.Is(again, err) {
				t.Fatalf("the refusal must latch: %v", again)
			}
			entries, rerr := os.ReadDir(s.Dir)
			if rerr != nil || len(entries) != 2 { // the run and store.json
				t.Fatalf("%v %v", rerr, entries)
			}
		})
	}
}

func TestClosedReopenedWriterCreatesNoRun(t *testing.T) {
	s, _ := interrupted(t)
	w := proceed(t, s)
	closeWriter(t, w)
	if err := w.Append(started(runB, reopenAt)); err == nil {
		t.Fatal("append after Close succeeded")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, runB)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a new run directory appeared: %v", err)
	}
}

func overwrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), fileMode); err != nil {
		t.Fatal(err)
	}
}

func TestReopenRefusalsLeaveLogByteIdentical(t *testing.T) {
	var unsupported *UnsupportedSchemaError
	is := func(target error) func(error) bool {
		return func(err error) bool { return errors.Is(err, target) }
	}
	cases := map[string]struct {
		damage func(t *testing.T, s Store, path string)
		want   func(error) bool
	}{
		"locked": {func(t *testing.T, s Store, _ string) {
			lock, err := acquireRunLock(filepath.Join(s.Dir, runA, lockFile), false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := lock.release(); err != nil {
					t.Error(err)
				}
			})
		}, is(ErrRunLocked)},
		"terminal": {func(t *testing.T, _ Store, path string) {
			line, err := json.Marshal(finished(runA, 3, "failed", reopenAt))
			if err != nil {
				t.Fatal(err)
			}
			appendBytes(t, path, string(line)+"\n{\"torn")
		}, is(ErrRunTerminal)},
		"newer schema": {func(t *testing.T, _ Store, path string) {
			appendBytes(t, path, `{"event_schema_version":999,"type":"later"}`+"\n{\"torn")
		}, func(err error) bool { return errors.As(err, &unsupported) && unsupported.Version == 999 }},
		"corrupt middle": {func(t *testing.T, _ Store, path string) {
			line, err := json.Marshal(ready(runA, 3))
			if err != nil {
				t.Fatal(err)
			}
			appendBytes(t, path, "not json\n"+string(line)+"\n")
		}, is(ErrCorruptLog)},
		"only a torn line": {func(t *testing.T, _ Store, path string) { overwrite(t, path, `{"torn`) }, is(ErrCorruptLog)},
		"newer store format": {func(t *testing.T, s Store, _ string) {
			overwrite(t, filepath.Join(s.Dir, formatFile), `{"store_format":99}`)
		}, func(err error) bool { var format *FormatError; return errors.As(err, &format) }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			s.lockPause = func(time.Duration) {}
			tc.damage(t, s, path)
			before := readBytes(t, path)
			r, err := s.Reopen(runA)
			if r != nil || !tc.want(err) {
				t.Fatalf("refusal: %v", err)
			}
			if readBytes(t, path) != before {
				t.Fatal("a refusal changed the log")
			}
			if name != "locked" { // there the test itself holds the lock
				assertLockFree(t, s)
			}
		})
	}
}

func TestReopenRefusesAMissingRunWithoutCreatingIt(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "runs")}
	for _, id := range []string{runA, "../x", ""} {
		if _, err := s.Reopen(id); !errors.Is(err, ErrRunNotFound) {
			t.Fatalf("%q: %v", id, err)
		}
	}
	if _, err := os.Lstat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refusal created the store: %v", err)
	}
	if err := os.MkdirAll(s.Dir, dirMode); err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(s.Dir, runA), "a file, not a run")
	if _, err := s.Reopen(runA); !errors.Is(err, ErrRunNotFound) {
		t.Fatal(err)
	}
}

func TestReopenRefusesMissingFilesAndALogThatIsNotAFile(t *testing.T) {
	for name, damage := range map[string]func(path string) error{
		"no log":             os.Remove,
		"no graph":           func(path string) error { return os.Remove(filepath.Join(filepath.Dir(path), graphFile)) },
		"log is a directory": func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, dirMode)) },
		"log is a symlink": func(path string) error {
			if err := os.Rename(path, path+".real"); err != nil {
				return err
			}
			return os.Symlink(path+".real", path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			if err := damage(path); err != nil {
				if name == "log is a symlink" {
					t.Skipf("symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			if _, err := s.Reopen(runA); !errors.Is(err, ErrCorruptLog) {
				t.Fatal(err)
			}
		})
	}
}

func TestReopenCreatesAMissingRunLock(t *testing.T) {
	s, _ := interrupted(t)
	if err := os.Remove(filepath.Join(s.Dir, runA, lockFile)); err != nil {
		t.Fatal(err)
	}
	appendAll(t, proceed(t, s), resumed(runA, 3))
}

func TestProceedRefusesALogChangedUnderTheLock(t *testing.T) {
	grow := func(t *testing.T, path string) { appendBytes(t, path, "more") }
	replace := func(t *testing.T, path string) {
		overwrite(t, path+".new", readBytes(t, path))
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	shrink := func(t *testing.T, path string) {
		data := readBytes(t, path)
		overwrite(t, path, data[:len(data)-20])
	}
	cases := map[string]struct {
		tail   string
		change func(t *testing.T, path string)
	}{
		"grown, torn tail":    {`{"torn`, grow},
		"replaced, torn tail": {`{"torn`, replace},
		"grown":               {"", grow},
		"replaced":            {"", replace},
		"shrunk":              {"", shrink},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			appendBytes(t, path, tc.tail)
			r := reopen(t, s)
			tc.change(t, path)
			before := readBytes(t, path)
			w, err := r.Proceed()
			if w != nil {
				closeWriter(t, w)
			}
			if !errors.Is(err, ErrCorruptLog) || readBytes(t, path) != before {
				t.Fatalf("%v", err)
			}
			assertLockFree(t, s)
		})
	}
}

func assertLockFree(t *testing.T, s Store) {
	t.Helper()
	lock, err := acquireRunLock(filepath.Join(s.Dir, runA, lockFile), false)
	if err != nil {
		t.Fatalf("the run lock was not released: %v", err)
	}
	if err := lock.release(); err != nil {
		t.Fatal(err)
	}
}

// The Writer owns the lock after Proceed: closing the Reopening, as a deferred
// Close does, must not let a second writer in.
func TestCloseAfterProceedKeepsTheWritersLock(t *testing.T) {
	s, _ := interrupted(t)
	s.lockPause = func(time.Duration) {}
	r := reopen(t, s)
	w, err := r.Proceed()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeWriter(t, w) })
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if second, err := s.Reopen(runA); !errors.Is(err, ErrRunLocked) {
		if err == nil {
			err = second.Close()
		}
		t.Fatalf("a second reopen got in: %v", err)
	}
}

// A live writer holds the lock for the whole run: Reopen gives up after a
// bounded number of attempts instead of waiting for it to exit.
func TestReopenOfALiveRunGivesUp(t *testing.T) {
	pauses := 0
	s := Store{Dir: t.TempDir(), lockPause: func(time.Duration) { pauses++ }}
	w := s.NewWriter(nil)
	t.Cleanup(func() { closeWriter(t, w) })
	appendAll(t, w, started(runA, reopenAt))
	if _, err := s.Reopen(runA); !errors.Is(err, ErrRunLocked) {
		t.Fatal(err)
	}
	if pauses != reopenLockAttempts-1 {
		t.Fatalf("pauses: %d", pauses)
	}
}

func TestReopenOutlastsAReadersProbe(t *testing.T) {
	s, _ := interrupted(t)
	probe, err := os.Open(filepath.Join(s.Dir, runA, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := probe.Close(); err != nil {
			t.Error(err)
		}
	})
	if held, err := tryLock(probe, false, false); err != nil || !held {
		t.Fatal(held, err)
	}
	pauses := 0
	s.lockPause = func(time.Duration) {
		pauses++
		if pauses == 1 {
			if err := unlock(probe); err != nil {
				t.Error(err)
			}
		}
	}
	reopen(t, s)
	if pauses != 1 {
		t.Fatalf("pauses: %d", pauses)
	}
}

func TestResumeCountSurvivesTheSnapshot(t *testing.T) {
	s, _ := interrupted(t)
	w := proceed(t, s)
	appendAll(t, w, resumed(runA, 3), finished(runA, 4, "succeeded", reopenAt))
	closeWriter(t, w)
	s.parsed = func(string) { t.Error("the log was parsed despite a trusted snapshot") }
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].ResumeCount != 1 {
		t.Fatalf("%v %+v", err, list)
	}
}

// Continuing the owned-process record of a reopened run is F3.4 task O6
// (ADR-0083 decision 7). Until then neither phase touches the file.
func TestReopenLeavesTheProcessRecordAlone(t *testing.T) {
	s, _ := interrupted(t)
	record := filepath.Join(s.Dir, runA, processesFile)
	const left = `{"type":"runner","version":1,"pid":4242}` + "\n" + `{"type":"starting","entry":1,"kind":"shell"`
	overwrite(t, record, left)
	if err := reopen(t, s).Close(); err != nil {
		t.Fatal(err)
	}
	w := proceed(t, s)
	if w.Processes() != nil {
		t.Fatal("a reopened writer has no process record")
	}
	appendAll(t, w, resumed(runA, 3), finished(runA, 4, "cancelled", reopenAt))
	closeWriter(t, w)
	if got := readBytes(t, record); got != left {
		t.Fatalf("the process record changed: %q", got)
	}
}
