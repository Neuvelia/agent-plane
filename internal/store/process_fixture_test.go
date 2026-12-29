//go:build !windows

package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// recordedRun is a run with an owned-process record whose every write is checked
// against the run lock and can be made to fail.
type recordedRun struct {
	*Writer
	t      *testing.T
	store  Store
	stderr *lockedBuffer
	file   *watchedRecord
}

func newRecordedRun(t *testing.T, s Store) *recordedRun {
	t.Helper()
	r := &recordedRun{t: t, store: s, stderr: &lockedBuffer{}}
	r.Writer = recordingWriter(s, []byte("schema_version: 0\n"), r.stderr)
	create := r.processes.ops.create
	r.processes.ops.create = func(path string) (processRecordFile, error) {
		file, err := create(path)
		if err != nil {
			return nil, err
		}
		r.file = &watchedRecord{File: file.(*os.File), t: t, locks: []string{
			filepath.Join(filepath.Dir(path), lockFile), filepath.Join(s.Dir, runA, lockFile)}}
		return r.file, nil
	}
	return r
}

// startRecordedRun also stores the first event of runA.
func startRecordedRun(t *testing.T, s Store) *recordedRun {
	t.Helper()
	r := newRecordedRun(t, s)
	r.append(started(runA, time.Now().UTC()))
	return r
}

func (r *recordedRun) append(e events.Event) {
	r.t.Helper()
	if err := r.Append(e); err != nil {
		r.t.Fatal(err)
	}
}

// failLog makes the next event fail; the store's fs must be a recFS with failSync 2.
func (r *recordedRun) failLog() {
	r.t.Helper()
	if err := r.Append(ev(runA, 2, events.NodeReady, events.NodeReadyPayload{}, time.Now().UTC())); err == nil {
		r.t.Fatal("the injected log failure did not happen")
	}
	if held, err := runLockHeld(filepath.Join(r.store.Dir, runA, lockFile)); err != nil || held {
		r.t.Fatalf("the lock must be free after a log failure: held=%v err=%v", held, err)
	}
}

// start announces one identified process.
func (r *recordedRun) start(kind ProcessKind, node string, pid int) proctree.RecordEntry {
	r.t.Helper()
	entry := r.Processes().Recorder(kind, node).Starting()
	if entry == nil {
		r.t.Fatal("no entry for a process of a live run")
	}
	entry.Started(proctree.Identity{PID: pid, Start: uint64(pid) * 10})
	return entry
}

func (r *recordedRun) path() string { return filepath.Join(r.store.Dir, runA, processesFile) }

func (r *recordedRun) raw() string {
	r.t.Helper()
	data, err := os.ReadFile(r.path())
	if err != nil {
		r.t.Fatal(err)
	}
	return string(data)
}

func (r *recordedRun) segment() ProcessSegment {
	r.t.Helper()
	segments, err := r.store.ReadProcesses(runA)
	if err != nil || len(segments) != 1 {
		r.t.Fatalf("segments %+v, err %v", segments, err)
	}
	return segments[0]
}

func (r *recordedRun) requireNoFile() {
	r.t.Helper()
	if _, err := os.Lstat(r.path()); !errors.Is(err, os.ErrNotExist) {
		r.t.Fatalf("the record must not exist: %v", err)
	}
}

// requireOneWarning checks the whole of stderr: one line with the reason, and no
// path of the store.
func (r *recordedRun) requireOneWarning(reason string) {
	r.t.Helper()
	r.processes.awaitNotice()
	text := r.stderr.String()
	if strings.Count(text, "\n") != 1 || !strings.HasSuffix(text, "\n") || !strings.Contains(text, reason) || !strings.Contains(text, "is incomplete") {
		r.t.Fatalf("want one line with %q, got %q", reason, text)
	}
	if strings.Contains(text, r.store.Dir) || strings.Contains(text, processesFile) {
		r.t.Fatalf("the line holds a path: %q", text)
	}
}

// watchedRecord fails the test when a line is written while nobody holds the run
// lock. fail, when set, decides the outcome of a write instead of the disk.
type watchedRecord struct {
	*os.File
	t     *testing.T
	locks []string
	fail  func(data []byte) (keep int, err error)
}

func (w *watchedRecord) Write(data []byte) (int, error) {
	if !w.locked() {
		w.t.Errorf("a line was written while the run lock was free: %q", data)
	}
	if w.fail == nil {
		return w.File.Write(data)
	}
	keep, failure := w.fail(data)
	n, err := w.File.Write(data[:keep])
	return n, errors.Join(err, failure)
}

func (w *watchedRecord) locked() bool {
	for _, path := range w.locks {
		if held, err := runLockHeld(path); err == nil && held {
			return true
		}
	}
	return false
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// failingLogStore is a store whose second log sync fails, as a full disk does.
func failingLogStore(t *testing.T) Store {
	dir := t.TempDir()
	return Store{Dir: dir, fs: &recFS{dir: dir, failSync: 2}}
}
