package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var errProcessRecordFull = errors.New("size limit reached")

// noticeWait bounds how long Writer.Close waits for the notice to be written.
const noticeWait = time.Second

// ProcessRecord writes the owned-process record of the run its Writer stores. It
// never decides whether a process runs: no method returns an error, and a record
// that cannot be written stops, marks itself incomplete and prints one line.
//
// That line never holds the run: one goroutine per record, started with the
// line, writes it. Writer.Close waits noticeWait for it, without mu and without
// the run lock. A stderr that nobody reads keeps the goroutine blocked in Write
// after Close, until it is read or the process exits.
//
// A nil *ProcessRecord is valid and records nothing. Methods are safe for
// concurrent use.
type ProcessRecord struct {
	warnings io.Writer
	ops      processRecordOps

	// mu serialises every line with the end of recording, so that no line can
	// follow the release of the run lock. No Tree method may be called under it:
	// Tree.Empty calls Ended, which takes it.
	mu    sync.Mutex
	file  processRecordFile
	path  string // where the file is once the run directory is published
	runID string
	size  int64
	torn  bool // the file ends in a part of a line
	begun bool // the runner line is in the file
	// keep means that an earlier segment may have left something, or that this
	// runner could not join the record, so the file stays whatever this runner's
	// processes did.
	keep bool
	// stopped is why recording ended early. unmarked means that its incomplete
	// line is not in the file yet.
	stopped  incompleteReason
	unmarked bool
	// printed is closed when the write of the notice returned; nil until there
	// is a notice.
	printed chan struct{}
	sealed  bool // the run is over; every later call is ignored

	entries uint64 // number of the last entry
	open    int    // announced entries that have not ended, recorded or not
	tracked map[*trackedGroup]struct{}
}

// processRecordFile is the part of *os.File the record needs.
type processRecordFile interface {
	io.WriteCloser
	Stat() (os.FileInfo, error)
}

// processRecordOps is the seam for deterministic failures.
type processRecordOps struct {
	create func(path string) (processRecordFile, error)
	remove func(path string) error
	// read and appendTo open the record a resumed run continues; appendTo gives
	// the file only if it is still the one read.
	read     func(dir string) ([]byte, os.FileInfo, error)
	appendTo func(dir string, read os.FileInfo) (processRecordFile, error)
	runner   func() processLine
	relock   lockRetry
	// wait returns when written is closed or it gives up.
	wait func(written <-chan struct{})
}

func osProcessRecordOps() processRecordOps {
	return processRecordOps{
		create:   createProcessRecord,
		remove:   os.Remove,
		read:     readProcessRecord,
		appendTo: appendProcessRecord,
		runner:   func() processLine { return runnerIdentity(os.Getpid()) },
		relock:   defaultLockRetry(),
		wait:     waitForNotice,
	}
}

func waitForNotice(written <-chan struct{}) {
	timer := time.NewTimer(noticeWait)
	defer timer.Stop()
	select {
	case <-written:
	case <-timer.C:
	}
}

// createProcessRecord creates the file. O_EXCL never follows a symlink.
func createProcessRecord(path string) (processRecordFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, fileMode)
	if err != nil {
		return nil, err // not f: a nil *os.File in the interface would not be nil
	}
	return f, nil
}

// RecordProcesses switches the owned-process record (Processes) of this run on.
// Call it before the first Append, and only if every process of the run is
// passed to the record: a record without entries says that the run started
// nothing. The record covers processes started after the first Append returned,
// which creates the run directory or, for a reopened writer, adds this runner to
// the record, and before Close; one started earlier makes it incomplete, one
// started later is ignored. It does nothing for a writer that has already
// appended (a reopened one: its run_resumed), and on Windows.
//
// warnings receives at most one line per run, from any goroutine; nil discards it.
func (w *Writer) RecordProcesses(warnings io.Writer) {
	if !recordsProcesses || !w.beforeFirstEvent() {
		return
	}
	w.processes = newProcessRecord(warnings)
}

// beforeFirstEvent reports whether this writer can still take its first event.
func (w *Writer) beforeFirstEvent() bool {
	if !w.reopened {
		return w.runDir == ""
	}
	return w.file != nil && w.summary.ResumeCount == w.resumesBefore
}

func newProcessRecord(warnings io.Writer) *ProcessRecord {
	if warnings == nil {
		warnings = io.Discard
	}
	return &ProcessRecord{warnings: warnings, ops: osProcessRecordOps(), tracked: map[*trackedGroup]struct{}{}}
}

// Processes is the record of this writer's run; nil unless RecordProcesses
// switched it on.
func (w *Writer) Processes() *ProcessRecord { return w.processes }

// create makes the file in dir, which becomes the run directory final, and
// writes the runner line. The caller holds the run lock.
func (r *ProcessRecord) create(dir, final string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runID, r.path = filepath.Base(final), filepath.Join(final, processesFile)
	file, err := r.ops.create(filepath.Join(dir, processesFile))
	if err == nil {
		r.file = file
		err = r.write(r.ops.runner(), maxProcessLineBytes)
		r.begun = err == nil
	}
	if err != nil {
		r.stop(writeFailed, err)
	}
	r.mark() // recording may have ended before there was a file
}

// logFailed ends recording because the event log can no longer be written. The
// caller releases the run lock afterwards.
func (r *ProcessRecord) logFailed(runID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runID = runID
	r.stop(logFailed, nil)
}

// add writes one line about a process, or ends recording. It needs mu.
func (r *ProcessRecord) add(line processLine) {
	if r.stopped != "" {
		return
	}
	err := r.write(line, maxProcessEntryBytes)
	switch {
	case err == nil:
	case errors.Is(err, errProcessRecordFull):
		r.stop(sizeCap, nil)
	default:
		r.stop(writeFailed, err)
	}
}

// stop ends recording for the rest of the run. It needs mu. The first reason
// counts; a later call only tries again to write the missing incomplete line.
func (r *ProcessRecord) stop(reason incompleteReason, cause error) {
	if r.stopped != "" {
		r.mark()
		return
	}
	r.stopped, r.unmarked = reason, true
	r.mark()
	r.notify(fmt.Sprintf("is incomplete (%s%s); processes started from now on will not be found after a crash", reason, causeText(cause)))
}

// mark writes the incomplete line unless it is already there. It needs mu, or a
// sealed record.
func (r *ProcessRecord) mark() {
	if r.unmarked && r.write(processLine{Type: incompleteLine, Reason: r.stopped}, maxProcessLineBytes) == nil {
		r.unmarked = false
	}
}

// write appends one line in one write, on a line of its own even after a write
// that was cut short. It needs mu, or a sealed record. There is no fsync: the
// page cache survives the runner, and a power loss ends the processes too
// (ADR-0083 decision 2).
func (r *ProcessRecord) write(line processLine, limit int) error {
	if r.file == nil {
		return errors.New("no file")
	}
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode line: %w", err)
	}
	data = append(data, '\n')
	if r.torn {
		data = append([]byte{'\n'}, data...)
	}
	if r.size+int64(len(data)) > int64(limit) {
		return errProcessRecordFull
	}
	n, err := r.file.Write(data)
	r.size += int64(n)
	if n > 0 {
		r.torn = data[n-1] != '\n'
	}
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}

// notify hands the one line a run may print about its record to a goroutine of
// its own and never waits for it. It needs mu, or a sealed record.
func (r *ProcessRecord) notify(text string) {
	if r.printed != nil {
		return
	}
	run := ""
	if r.runID != "" {
		run = " of run " + r.runID
	}
	line := "warning: the process record" + run + " " + text + "\n"
	written := make(chan struct{})
	r.printed = written
	go func() {
		defer close(written)
		_, _ = io.WriteString(r.warnings, line) // a failed write has nowhere to go
	}()
}

// awaitNotice gives the line of a run time to appear before the command exits.
// Neither mu nor the run lock may be held.
func (r *ProcessRecord) awaitNotice() {
	if r == nil {
		return
	}
	r.mu.Lock()
	written := r.printed
	r.mu.Unlock()
	if written != nil {
		r.ops.wait(written)
	}
}

// causeText names the system error only: a wrapped one can carry a path.
func causeText(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return ": " + errno.Error()
	}
	return ""
}
