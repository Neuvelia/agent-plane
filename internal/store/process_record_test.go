//go:build !windows

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func TestProcessRecordRoundTrip(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.start(ProcessShell, "build", 4001).Ended()
	r.start(ProcessAgent, "review", 4002)
	r.Processes().Recorder(ProcessGate, "review").Starting() // its identity could not be read
	got := r.segment()
	if got.Runner == nil || got.Runner.Version != ProcessRecordVersion || got.Runner.PID != os.Getpid() || !got.Complete || got.Closed {
		t.Fatalf("%+v %+v", got, got.Runner)
	}
	want := []ProcessEntry{
		{Number: 1, Kind: ProcessShell, NodeID: "build", Identity: &proctree.Identity{PID: 4001, Start: 40010}, Ended: true},
		{Number: 2, Kind: ProcessAgent, NodeID: "review", Identity: &proctree.Identity{PID: 4002, Start: 40020}},
		{Number: 3, Kind: ProcessGate, NodeID: "review"},
	}
	if !reflect.DeepEqual(got.Entries, want) {
		t.Fatalf("entries %+v", got.Entries)
	}
	closeWriter(t, r.Writer)
	if got := r.segment(); !got.Closed || !got.Complete || r.stderr.String() != "" {
		t.Fatalf("%+v stderr %q", got, r.stderr.String())
	}
}

func TestProcessRecordRunnerLineIdentifiesThisProcess(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no readable process identity on this platform (ADR-0083 decision 8)")
	}
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	defer closeWriter(t, r.Writer)
	host, hostErr := proctree.ReadHost()
	self, selfErr := proctree.ReadProcess(os.Getpid())
	if hostErr != nil || selfErr != nil {
		t.Fatal(hostErr, selfErr)
	}
	got := r.segment().Runner
	if got.Host == nil || *got.Host != host || got.StartTime == nil || *got.StartTime != self.Start {
		t.Fatalf("runner %+v, want %+v %+v", got, host, self)
	}
}

func TestProcessRecordIsPrivate(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	defer closeWriter(t, r.Writer)
	if info, err := os.Lstat(r.path()); err != nil || info.Mode() != 0o600 {
		t.Fatalf("%v %v", info.Mode(), err)
	}
}

// logOrderFS reports what the record holds when the event log is created.
type logOrderFS struct {
	osFS
	atLog []byte
}

func (f *logOrderFS) CreateLog(path string) (logFile, error) {
	f.atLog, _ = os.ReadFile(filepath.Join(filepath.Dir(path), processesFile))
	return f.osFS.CreateLog(path)
}

func TestRunnerLineIsWrittenBeforeTheFirstEvent(t *testing.T) {
	fs := &logOrderFS{}
	r := startRecordedRun(t, Store{Dir: t.TempDir(), fs: fs})
	defer closeWriter(t, r.Writer)
	if text := string(fs.atLog); !strings.HasPrefix(text, `{"type":"runner",`) || strings.Count(text, "\n") != 1 {
		t.Fatalf("record when the log was created: %q", text)
	}
}

func TestCloseRemovesTheRecordOnlyWhenEveryGroupWasSeenEmpty(t *testing.T) {
	cases := map[string]struct {
		run     func(r *recordedRun)
		removed bool
	}{
		"nothing started": {func(*recordedRun) {}, true},
		"every group ended": {func(r *recordedRun) {
			r.start(ProcessShell, "a", 4001).Ended()
			r.start(ProcessGate, "a", 4002).Ended()
		}, true},
		"a failed start":    {func(r *recordedRun) { r.Processes().Recorder(ProcessShell, "a").Starting().Ended() }, true},
		"one group is left": {func(r *recordedRun) { r.start(ProcessShell, "a", 4001).Ended(); r.start(ProcessShell, "b", 4002) }, false},
		"one group ended twice": {func(r *recordedRun) {
			entry := r.start(ProcessShell, "a", 4001)
			r.start(ProcessShell, "b", 4002)
			entry.Ended()
			entry.Ended()
		}, false},
		"no identity": {func(r *recordedRun) { r.Processes().Recorder(ProcessShell, "a").Starting() }, false},
		"empty when asked again": {func(r *recordedRun) {
			recorder := r.Processes().Recorder(ProcessShell, "a")
			entry, asked := recorder.Starting(), 0
			recorder.Track(func() bool { // Tree.Empty calls Ended on the caller's goroutine
				if asked++; asked == 1 {
					return false
				}
				entry.Ended()
				return true
			})()
		}, true},
		"empty but Ended is still on its way": {func(r *recordedRun) {
			recorder := r.Processes().Recorder(ProcessShell, "a")
			recorder.Starting()
			recorder.Track(func() bool { return true })
		}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := startRecordedRun(t, Store{Dir: t.TempDir()})
			tc.run(r)
			closeWriter(t, r.Writer)
			if tc.removed {
				r.requireNoFile()
			} else if !r.segment().Closed || !strings.HasSuffix(r.raw(), "{\"type\":\"closed\"}\n") {
				t.Fatalf("record %q", r.raw())
			}
			if r.stderr.String() != "" {
				t.Fatalf("stderr %q", r.stderr.String())
			}
			closeWriter(t, r.Writer) // a second Close changes and prints nothing
			if r.stderr.String() != "" {
				t.Fatalf("stderr %q", r.stderr.String())
			}
		})
	}
}

func TestSettledGroupIsForgotten(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	recorder := r.Processes().Recorder(ProcessShell, "a")
	entry, asked := recorder.Starting(), 0
	settle := recorder.Track(func() bool { asked++; entry.Ended(); return true })
	settle()
	closeWriter(t, r.Writer)
	if asked != 1 {
		t.Fatalf("the check of an empty group ran %d times", asked)
	}
}

func TestRecordIgnoresCallsAfterClose(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	recorder := r.Processes().Recorder(ProcessAgent, "abandoned")
	entry := recorder.Starting()
	settle := recorder.Track(func() bool { return false })
	closeWriter(t, r.Writer)
	before := r.raw()
	entry.Started(proctree.Identity{PID: 4001, Start: 1})
	entry.Ended()
	settle()
	recorder.Track(func() bool { t.Error("asked after the run"); return true })
	if late := recorder.Starting(); late != nil {
		t.Fatalf("a call after the run must give a nil interface, got %#v", late)
	}
	if r.raw() != before || r.stderr.String() != "" {
		t.Fatalf("record changed after close: %q, stderr %q", r.raw(), r.stderr.String())
	}
}

func TestWriterWithoutARecordAcceptsRecorderCalls(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := s.NewWriter(nil)
	recorder := w.Processes().Recorder(ProcessShell, "a")
	if entry := recorder.Starting(); entry != nil {
		t.Fatalf("%#v", entry)
	}
	recorder.Track(func() bool { t.Error("asked"); return true })()
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadProcesses(runA); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a plain writer must not create a record: %v", err)
	}
	closeWriter(t, w)
}

func TestFailedRecordWriteStopsRecordingOnce(t *testing.T) {
	for name, keep := range map[string]int{"nothing written": 0, "torn line": 9} {
		t.Run(name, func(t *testing.T) {
			r := startRecordedRun(t, Store{Dir: t.TempDir()})
			r.start(ProcessShell, "a", 4001)
			failures := 1
			r.file.fail = func(data []byte) (int, error) {
				if failures == 0 {
					return len(data), nil
				}
				failures--
				return keep, &os.PathError{Op: "write", Path: r.path(), Err: syscall.ENOSPC}
			}
			before := r.raw()
			second := r.start(ProcessShell, "b", 4002) // fails; the caller still gets its entry
			after := r.raw()
			r.start(ProcessShell, "c", 4003).Ended()
			second.Ended()
			if r.raw() != after {
				t.Fatalf("a line was written after recording stopped: %q", r.raw())
			}
			r.append(finished(runA, 2, "succeeded", time.Now().UTC()))
			r.requireOneWarning("(write_failed: no space left on device)")
			got := r.segment()
			if got.Complete || got.Closed || len(got.Entries) != 1 || got.Entries[0].Identity == nil {
				t.Fatalf("%+v", got)
			}
			torn := strings.TrimPrefix(after, before)
			if want := `{"type":"incomplete","reason":"write_failed"}` + "\n"; torn != want && torn != `{"type":"`+"\n"+want {
				t.Fatalf("after the failure: %q", torn)
			}
			closeWriter(t, r.Writer) // process a is left
			if got := r.segment(); !got.Closed || got.Complete {
				t.Fatalf("%+v", got)
			}
			r.requireOneWarning("write_failed")
		})
	}
}

func TestIncompleteRecordIsRemovedWhenEveryGroupWasSeenEmpty(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.file.fail = func([]byte) (int, error) { return 0, syscall.ENOSPC }
	r.start(ProcessShell, "a", 4001).Ended()
	closeWriter(t, r.Writer)
	r.requireNoFile()
}

func TestUnrecordedProcessThatIsLeftKeepsTheRecord(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	full := true
	r.file.fail = func(data []byte) (int, error) {
		if full {
			return 0, syscall.ENOSPC
		}
		return len(data), nil
	}
	r.start(ProcessShell, "a", 4001) // neither its line nor the incomplete line fits
	if got := r.segment(); !got.Complete {
		t.Fatalf("%+v", got)
	}
	full = false
	closeWriter(t, r.Writer)
	if got := r.segment(); got.Complete || !got.Closed {
		t.Fatalf("a closed record must not look complete: %q", r.raw())
	}
}

func TestRecordThatCannotBeClosedDoesNotLookComplete(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.file.fail = func(data []byte) (int, error) {
		if strings.Contains(string(data), "closed") {
			return len(data), nil
		}
		return 0, syscall.ENOSPC
	}
	r.start(ProcessShell, "a", 4001)
	closeWriter(t, r.Writer)
	if strings.Contains(r.raw(), "closed") {
		t.Fatalf("closed without the incomplete line: %q", r.raw())
	}
	r.requireOneWarning("write_failed")
}

func TestRecordThatCannotBeCreatedDoesNotFailTheRun(t *testing.T) {
	r := newRecordedRun(t, Store{Dir: t.TempDir()})
	r.processes.ops.create = func(path string) (processRecordFile, error) {
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EACCES}
	}
	r.append(started(runA, time.Now().UTC()))
	r.start(ProcessShell, "a", 4001)
	r.append(finished(runA, 2, "succeeded", time.Now().UTC()))
	closeWriter(t, r.Writer)
	r.requireNoFile()
	r.requireOneWarning("(write_failed: permission denied)")
}

func TestRecordStopsAtTheSizeCap(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	node := strings.Repeat("n", 1<<20)
	for range 4 {
		r.start(ProcessShell, node, 4001)
	}
	if size := len(r.raw()); size > maxProcessEntryBytes+100 || size < 2<<20 {
		t.Fatalf("record is %d bytes", size)
	}
	if !strings.HasSuffix(r.raw(), `{"type":"incomplete","reason":"size_cap"}`+"\n") {
		t.Fatal("no size_cap line at the end")
	}
	r.requireOneWarning("(size_cap)")
	closeWriter(t, r.Writer)
	if got := r.segment(); got.Complete || !got.Closed || len(got.Entries) != 2 {
		t.Fatalf("complete=%v closed=%v entries=%d", got.Complete, got.Closed, len(got.Entries))
	}
}

func TestConcurrentNodesWriteWholeLines(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	const nodes = 40
	var wg sync.WaitGroup
	for i := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			entry := r.start(ProcessShell, fmt.Sprintf("n%d", i), 5000+i)
			if i%2 == 0 {
				entry.Ended()
			}
		}()
	}
	wg.Wait()
	got := r.segment()
	if !got.Complete || len(got.Entries) != nodes {
		t.Fatalf("complete=%v entries=%d", got.Complete, len(got.Entries))
	}
	for _, e := range got.Entries {
		var i int
		if _, err := fmt.Sscanf(e.NodeID, "n%d", &i); err != nil || e.Identity == nil || e.Identity.PID != 5000+i || e.Ended != (i%2 == 0) {
			t.Fatalf("%+v", e)
		}
	}
	closeWriter(t, r.Writer)
}

func TestRecordHoldsNoArgvEnvironmentOrPath(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	stdin, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd := exec.Command("/bin/sh", "-c", "read line # ARGV-SECRET")
	cmd.Dir = filepath.Join(t.TempDir(), "DIR-SECRET")
	if err := os.Mkdir(cmd.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd.Env, cmd.Stdin = []string{"NAME_SECRET=VALUE-SECRET"}, stdin
	recorder := r.Processes().Recorder(ProcessShell, "a")
	tree, err := proctree.StartRecorded(cmd, nil, recorder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = release.Close()
		if _, err := tree.Terminate(context.Background(), proctree.Policy{}); err != nil {
			t.Error(err)
		}
	})
	recorder.Track(tree.Empty)()
	closeWriter(t, r.Writer) // the child is still alive
	text := r.raw()
	if got := r.segment(); !got.Closed || len(got.Entries) != 1 || got.Entries[0].Ended {
		t.Fatalf("%q", text)
	}
	for _, private := range []string{"SECRET", "/", "sh", "read"} {
		if strings.Contains(strings.ReplaceAll(text, `"kind":"shell"`, ""), private) {
			t.Fatalf("the record holds %q: %s", private, text)
		}
	}
	allowed := map[string]bool{"type": true, "version": true, "boot_id": true, "pid_namespace": true, "pid": true, "start_time": true, "entry": true, "kind": true, "node_id": true}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatal(err)
		}
		for name := range fields {
			if !allowed[name] {
				t.Fatalf("unexpected field %q in %s", name, line)
			}
		}
	}
}

func TestRecordOfARealProcessThatExitedIsRemoved(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	recorder := r.Processes().Recorder(ProcessShell, "a")
	tree, err := proctree.StartRecorded(exec.Command("/bin/sh", "-c", "exit 0"), nil, recorder)
	if err != nil {
		t.Fatal(err)
	}
	settle := recorder.Track(tree.Empty)
	if err := tree.Wait(); err != nil {
		t.Fatal(err)
	}
	settle()
	closeWriter(t, r.Writer)
	r.requireNoFile()
}

func TestShortWriteWithoutAnErrorStopsRecording(t *testing.T) {
	r := startRecordedRun(t, Store{Dir: t.TempDir()})
	r.file.fail = func(data []byte) (int, error) {
		r.file.fail = nil
		return len(data) - 5, nil
	}
	r.start(ProcessShell, "a", 4001)
	if got := r.segment(); got.Complete || !strings.HasSuffix(r.raw(), "\n"+`{"type":"incomplete","reason":"write_failed"}`+"\n") {
		t.Fatalf("record %q", r.raw())
	}
	r.requireOneWarning("(write_failed)")
	closeWriter(t, r.Writer)
}

func TestEntryLinesMayFillTheRecordUpToTheCap(t *testing.T) {
	const line = `{"type":"starting","entry":1,"kind":"shell","node_id":"a"}` + "\n"
	for name, over := range map[string]int64{"exactly the cap": 0, "one byte more": 1} {
		t.Run(name, func(t *testing.T) {
			r := startRecordedRun(t, Store{Dir: t.TempDir()})
			r.processes.size = maxProcessEntryBytes - int64(len(line)) + over
			r.Processes().Recorder(ProcessShell, "a").Starting()
			if written := strings.HasSuffix(r.raw(), line); written != (over == 0) {
				t.Fatalf("record %q", r.raw())
			}
			closeWriter(t, r.Writer)
		})
	}
}

func TestProcessStartedBeforeTheRunDirectoryMakesTheRecordIncomplete(t *testing.T) {
	r := newRecordedRun(t, Store{Dir: t.TempDir()})
	r.start(ProcessShell, "early", 4001)
	r.append(started(runA, time.Now().UTC()))
	if got := r.segment(); got.Runner == nil || got.Complete || len(got.Entries) != 0 {
		t.Fatalf("record %q", r.raw())
	}
	r.requireOneWarning("write_failed")
	closeWriter(t, r.Writer)
	if got := r.segment(); !got.Closed || strings.Count(r.raw(), "incomplete") != 1 {
		t.Fatalf("record %q", r.raw())
	}
}

func TestRecordAcceptsNoWarningsWriter(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := recordingWriter(s, nil, nil)
	w.Processes().Recorder(ProcessShell, "early").Starting() // prints the one line
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	closeWriter(t, w)
}

func TestCreateProcessRecordNeverOpensWhatIsThere(t *testing.T) {
	dir := t.TempDir()
	existing, link, target := filepath.Join(dir, "existing"), filepath.Join(dir, "link"), filepath.Join(dir, "target")
	if err := errors.Join(os.WriteFile(existing, []byte("keep"), 0o600), os.Symlink(target, link)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, link} {
		if file, err := createProcessRecord(path); !errors.Is(err, os.ErrExist) || file != nil {
			t.Errorf("%s: %v %v", filepath.Base(path), file, err)
		}
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file was created through the symlink: %v", err)
	}
}
