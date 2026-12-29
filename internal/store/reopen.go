package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Reopening an interrupted run for appending (F3.3 FR2, ADR-0070 decisions 1
// and 7) has two phases, so that every precondition can be checked under the run
// lock before the first write. Reopen refuses with one of these errors, with
// ErrRunLocked, *UnsupportedSchemaError or *FormatError; a refusal leaves the
// log byte-identical.
var (
	// ErrRunNotFound means the store holds no run directory with that ID.
	ErrRunNotFound = errors.New("no such run")
	// ErrRunTerminal means the log ends in run_finished: there is nothing to resume.
	ErrRunTerminal = errors.New("run has already finished")
	// ErrCorruptLog means the run's files cannot be trusted to be appended to.
	ErrCorruptLog = errors.New("corrupt run log")
	// ErrReopeningClosed means the Reopening no longer holds the run lock.
	ErrReopeningClosed = errors.New("reopened run is already closed")
)

// reopenLockAttempts bounds how often Reopen tries for the run lock. A reader
// probes the lock for a moment with a shared lock, which must not look like a
// live writer; a real writer keeps the lock for the whole run. The pauses total
// under 50 ms.
const reopenLockAttempts = 10

// Reopening is an interrupted run held under its lock and not yet modified. The
// caller checks its preconditions on Record and then calls Proceed to append or
// Close to leave the run as it was.
type Reopening struct {
	// Record is the run as read under the lock: status interrupted, Truncated
	// set when the log ends in a torn line.
	Record Record

	store Store
	dir   string
	lock  *runLock
	// info, size and tail describe the log that was read: its identity, its
	// length in bytes and the length of the bytes after the last newline.
	info os.FileInfo
	size int64
	tail int64
}

// Reopen takes the run lock and reads and validates the whole log. It writes
// nothing to the log; the only file it may create is a missing run.lock in an
// existing run directory (runs of format 0).
func (s Store) Reopen(runID string) (*Reopening, error) {
	dir, err := s.existingRunDir(runID)
	if err != nil {
		return nil, err
	}
	if _, err := s.ReadFormat(); err != nil {
		return nil, err
	}
	lock, err := s.lockForReopen(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, fmt.Errorf("reopen run %s: %w", runID, err)
	}
	r := &Reopening{store: s, dir: dir, lock: lock}
	if err := r.load(runID); err != nil {
		return nil, errors.Join(err, lock.release())
	}
	return r, nil
}

// existingRunDir names the run's directory without creating anything.
func (s Store) existingRunDir(runID string) (string, error) {
	if !ValidRunID(runID) {
		return "", fmt.Errorf("invalid run ID %q: %w", runID, ErrRunNotFound)
	}
	dir := filepath.Join(s.Dir, runID)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return "", fmt.Errorf("run %s: %w", runID, ErrRunNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("stat run directory: %w", err)
	}
	return dir, nil
}

// lockForReopen takes the run lock without waiting for a live writer to exit.
func (s Store) lockForReopen(path string) (*runLock, error) {
	pause := s.lockPause
	if pause == nil {
		pause = time.Sleep
	}
	for attempt := 1; ; attempt++ {
		lock, err := acquireRunLock(path, false)
		if !errors.Is(err, ErrRunLocked) || attempt == reopenLockAttempts {
			return lock, err
		}
		pause(time.Duration(attempt) * time.Millisecond)
	}
}

// load reads the run into Record. It does not use Read: Read probes the lock
// this Reopening holds and would report the run as running.
func (r *Reopening) load(runID string) error {
	graph, err := os.ReadFile(filepath.Join(r.dir, graphFile))
	if err != nil {
		return missingIsCorrupt(fmt.Errorf("read graph snapshot: %w", err))
	}
	data, err := r.readLog()
	if err != nil {
		return err
	}
	rec := Record{Graph: graph, Summary: Summary{RunID: runID, Status: StatusInterrupted}}
	// The log is in memory, so scanLog can fail only on what the log holds.
	finished, err := scanLog(&rec, bytes.NewReader(data), false)
	var unsupported *UnsupportedSchemaError
	switch {
	case errors.As(err, &unsupported):
		return err
	case err != nil:
		return fmt.Errorf("%w: %w", ErrCorruptLog, err)
	case len(rec.Events) == 0:
		return fmt.Errorf("%w: %s has no readable events", ErrCorruptLog, runID)
	case finished:
		return fmt.Errorf("run %s is %s: %w", runID, rec.Summary.Status, ErrRunTerminal)
	}
	rec.Summary.EventCount = len(rec.Events)
	rec.Summary.InterruptedAtSequence = rec.Summary.LastSequence
	r.Record = rec
	r.size = int64(len(data))
	r.tail = r.size - int64(bytes.LastIndexByte(data, '\n')+1)
	return nil
}

func missingIsCorrupt(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrCorruptLog, err)
	}
	return err
}

// readLog reads the whole log and remembers which file it was.
func (r *Reopening) readLog() ([]byte, error) {
	path := filepath.Join(r.dir, eventsFile)
	before, err := os.Lstat(path)
	if err != nil {
		return nil, missingIsCorrupt(fmt.Errorf("stat event log: %w", err))
	}
	f, info, err := openSameLog(path, os.O_RDONLY, before)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("read event log: %w", err)
	}
	r.info = info
	return data, nil
}

// openSameLog opens the log at path only when it is the regular file want
// describes, so a link or a replaced file is never read or written.
func openSameLog(path string, flag int, want os.FileInfo) (*os.File, os.FileInfo, error) {
	if !want.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s is not a regular file", ErrCorruptLog, eventsFile)
	}
	f, err := os.OpenFile(path, flag, fileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("open event log: %w", err)
	}
	info, err := f.Stat()
	if err == nil && !os.SameFile(want, info) {
		err = fmt.Errorf("%w: %s was replaced while it was opened", ErrCorruptLog, eventsFile)
	}
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, info, nil
}

// Proceed removes a torn final line, syncs the log and returns a Writer that
// appends to it and now owns the run lock. The first event it accepts is
// run_resumed. A Reopening proceeds at most once, and a failure releases the
// lock. A process that dies before appending leaves a log that reopens again.
func (r *Reopening) Proceed() (*Writer, error) {
	if r.lock == nil {
		return nil, ErrReopeningClosed
	}
	// Asked before the first write: an unreadable answer must not cost the torn
	// line or silently stop the run from keeping its values.
	resumable, err := r.hasManifest()
	if err != nil {
		return nil, errors.Join(err, r.Close())
	}
	f, err := r.openForAppend()
	if err != nil {
		return nil, errors.Join(err, r.Close())
	}
	summary := r.Record.Summary
	// The writer's run is live again: what a reader derives for a dead one does
	// not describe it.
	summary.Status, summary.InterruptedAtSequence, summary.Truncated = "", 0, false
	w := &Writer{
		store: r.store, file: f, lock: r.lock, runDir: r.dir,
		summary: summary, logBytes: r.size - r.tail,
		reopened: true, resumesBefore: summary.ResumeCount,
	}
	r.lock = nil
	if resumable {
		// A resumable run stays one: its values are kept for a later resume. The
		// manifest and input values are on disk and are not written again.
		w.launch = &launchRecord{kept: map[string]bool{}}
	}
	return w, nil
}

func (r *Reopening) hasManifest() (bool, error) {
	stat := r.store.statManifest
	if stat == nil {
		stat = os.Lstat
	}
	_, err := stat(filepath.Join(r.dir, manifestFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	}
	return false, fmt.Errorf("stat launch manifest: %w", err)
}

func (r *Reopening) openForAppend() (*os.File, error) {
	path := filepath.Join(r.dir, eventsFile)
	if r.tail > 0 {
		if err := r.removeTail(path); err != nil {
			return nil, fmt.Errorf("remove torn line: %w", err)
		}
	}
	f, info, err := openSameLog(path, os.O_WRONLY|os.O_APPEND, r.info)
	if err != nil {
		return nil, err
	}
	// removeTail checks the size before it truncates; a log without a torn
	// line reaches only this check.
	if info.Size() != r.size-r.tail {
		return nil, errors.Join(errChanged(), f.Close())
	}
	if err := f.Sync(); err != nil {
		return nil, errors.Join(fmt.Errorf("sync event log: %w", err), f.Close())
	}
	return f, nil
}

func errChanged() error {
	return fmt.Errorf("%w: %s changed while the run was locked", ErrCorruptLog, eventsFile)
}

// removeTail truncates through its own handle: Windows cannot truncate a file
// opened for appending.
func (r *Reopening) removeTail(path string) error {
	f, info, err := openSameLog(path, os.O_RDWR, r.info)
	if err != nil {
		return err
	}
	if info.Size() != r.size {
		err = errChanged()
	}
	if err == nil {
		err = f.Truncate(r.size - r.tail)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Processes reads the owned-process record of the run under the run lock, as
// ReadProcesses does. It writes nothing; a run without one gives os.ErrNotExist.
func (r *Reopening) Processes() ([]ProcessSegment, error) {
	if r.lock == nil {
		return nil, ErrReopeningClosed
	}
	f, data, err := r.store.openProcessFile(r.dir)
	if err != nil {
		return nil, fmt.Errorf("read process record of run %s: %w", r.Record.Summary.RunID, withoutPath(err))
	}
	_ = f.Close() // read only
	return parseProcessRecord(data), nil
}

// Close releases the lock and leaves the log as it was, a torn final line
// included. It does nothing after Proceed, whose Writer owns the lock.
func (r *Reopening) Close() error {
	lock := r.lock
	r.lock = nil
	return lock.release()
}

// admit refuses an append the writer cannot accept, before anything is written.
// A refused event latches like any other failure, so a caller that ignores the
// error cannot continue the log with a gap.
func (w *Writer) admit(e events.Event) error {
	if w.err != nil || !w.reopened {
		return w.err
	}
	if err := w.checkResumed(e); err != nil {
		return w.fail(err)
	}
	return nil
}

// checkResumed holds a reopened writer to its log: it stays open, starts with
// its only run_resumed, ends at run_finished, and every event is this run's and
// follows the last durable one.
// Sequence gaps are valid (omitted progress).
func (w *Writer) checkResumed(e events.Event) error {
	switch {
	case w.file == nil:
		return errors.New("append to a closed reopened run")
	case w.summary.FinishedAt != nil:
		return errors.New("append after run_finished")
	}
	return checkContinues(w.summary, w.summary.ResumeCount > w.resumesBefore, e)
}

// checkContinues holds e to the log summary describes; resumed reports that the
// log already has the run_resumed of this process.
func checkContinues(summary Summary, resumed bool, e events.Event) error {
	switch {
	case string(e.RunID) != summary.RunID:
		return fmt.Errorf("event of run %q appended to run %s", e.RunID, summary.RunID)
	case e.Sequence <= summary.LastSequence:
		return fmt.Errorf("event sequence %d does not follow %d", e.Sequence, summary.LastSequence)
	case !resumed && e.Type != events.RunResumed:
		return fmt.Errorf("first event of a resumed run is %q, not run_resumed", e.Type)
	case resumed && e.Type == events.RunResumed:
		return errors.New("a resumed run has one run_resumed")
	}
	return nil
}
