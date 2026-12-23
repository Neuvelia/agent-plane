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
)

var errProcessRecordFull = errors.New("size limit reached")

// ProcessRecord writes the owned-process record of the run its Writer stores. It
// never decides whether a process runs: no method returns an error, and a record
// that cannot be written stops, marks itself incomplete and prints one line.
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
	// stopped is why recording ended early. unmarked means that its incomplete
	// line is not in the file yet.
	stopped  incompleteReason
	unmarked bool
	warned   bool
	sealed   bool // the run is over; every later call is ignored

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
	runner func() processLine
	relock lockRetry
}

func osProcessRecordOps() processRecordOps {
	return processRecordOps{
		create: createProcessRecord,
		remove: os.Remove,
		runner: func() processLine { return runnerIdentity(os.Getpid()) },
		relock: defaultLockRetry(),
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
// which creates the run directory, and before Close; one started earlier makes it
// incomplete, one started later is ignored. It does nothing for a writer that
// has already appended or was reopened, and on Windows.
//
// warnings receives at most one line per run, from any goroutine; nil discards it.
func (w *Writer) RecordProcesses(warnings io.Writer) {
	if !recordsProcesses || w.runDir != "" || w.reopened {
		return
	}
	if warnings == nil {
		warnings = io.Discard
	}
	w.processes = &ProcessRecord{warnings: warnings, ops: osProcessRecordOps(), tracked: map[*trackedGroup]struct{}{}}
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
	r.runID, r.path = filepath.Base(final), filepath.Join(final, processesFile)
	file, err := r.ops.create(filepath.Join(dir, processesFile))
	if err == nil {
		r.file = file
		err = r.write(r.ops.runner(), maxProcessRecordBytes)
		r.begun = err == nil
	}
	notice := ""
	if err != nil {
		notice = r.stop(writeFailed, err)
	}
	r.mark() // recording may have ended before there was a file
	r.mu.Unlock()
	r.warn(notice)
}

// logFailed ends recording because the event log can no longer be written. The
// caller releases the run lock afterwards and only then prints the notice, so a
// slow stderr does not keep the run looking alive.
func (r *ProcessRecord) logFailed(runID string) (notice string) {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runID = runID
	return r.stop(logFailed, nil)
}

// add writes one line about a process, or ends recording. It needs mu and
// returns the text to print after mu is released, if any.
func (r *ProcessRecord) add(line processLine) (notice string) {
	if r.stopped != "" {
		return ""
	}
	err := r.write(line, maxProcessEntryBytes)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errProcessRecordFull):
		return r.stop(sizeCap, nil)
	}
	return r.stop(writeFailed, err)
}

// stop ends recording for the rest of the run. It needs mu. The first reason
// counts; a later call only tries again to write the missing incomplete line.
func (r *ProcessRecord) stop(reason incompleteReason, cause error) (notice string) {
	if r.stopped != "" {
		r.mark()
		return ""
	}
	r.stopped, r.unmarked = reason, true
	r.mark()
	return r.noticeOnce(fmt.Sprintf("is incomplete (%s%s); processes started from now on will not be found after a crash", reason, causeText(cause)))
}

// mark writes the incomplete line unless it is already there. It needs mu, or a
// sealed record.
func (r *ProcessRecord) mark() {
	if r.unmarked && r.write(processLine{Type: incompleteLine, Reason: r.stopped}, maxProcessRecordBytes) == nil {
		r.unmarked = false
	}
}

// write appends one line in one write, on a line of its own even after a write
// that was cut short. It needs mu, or a sealed record. There is no fsync: the
// page cache survives the runner, and a power loss ends the processes too
// (ADR-0083 decision 2).
func (r *ProcessRecord) write(line processLine, limit int64) error {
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
	if r.size+int64(len(data)) > limit {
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

// noticeOnce returns the one line a run may print about its record.
func (r *ProcessRecord) noticeOnce(text string) string {
	if r.warned {
		return ""
	}
	r.warned = true
	run := ""
	if r.runID != "" {
		run = " of run " + r.runID
	}
	return "warning: the process record" + run + " " + text + "\n"
}

// warn prints notice. A failed write has nowhere to be reported.
func (r *ProcessRecord) warn(notice string) {
	if notice != "" {
		_, _ = io.WriteString(r.warnings, notice)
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
