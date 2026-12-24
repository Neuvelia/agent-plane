package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// errRecordReplaced means that processes.jsonl is no longer the file that was
// read, so nothing is appended to it.
var errRecordReplaced = errors.New("the process record was replaced after it was read")

// LockedRecord is the owned-process record of one run held under the exclusive
// run lock, for the command that terminates what a dead runner left (ADR-0083
// decision 5). While it is open no runner, resume or prune can use the run, and
// readers report the run as running. It is not safe for concurrent use.
type LockedRecord struct {
	store  Store
	runID  string
	dir    string
	lock   *runLock
	record *os.File // the file Segments read; nil before it
}

// LockProcessRecord takes the run lock without waiting for a writer. Unlike
// Reopen it accepts a finished run, and it reads nothing of the event log. It
// returns ErrNoRun, ErrRunLocked, *FormatError or ErrLockUnsupported. It creates
// nothing for a run that does not exist; in one that does, at most a missing
// run.lock.
func (s Store) LockProcessRecord(runID string) (*LockedRecord, error) {
	if err := s.CheckRun(runID); err != nil {
		return nil, err
	}
	if _, err := s.ReadFormat(); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Dir, runID)
	path := filepath.Join(dir, lockFile)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("lock run %s: %w", runID, errLockNotRegular)
	}
	lock, err := s.lockForReopen(path)
	if err != nil {
		return nil, fmt.Errorf("lock run %s: %w", runID, withoutPath(err))
	}
	return &LockedRecord{store: s, runID: runID, dir: dir, lock: lock}, nil
}

// Segments reads the record as ReadProcesses does, and keeps the file that
// Resolve appends to. A run without a record gives os.ErrNotExist.
func (l *LockedRecord) Segments() ([]ProcessSegment, error) {
	f, data, err := l.store.openProcessFile(l.dir)
	if err != nil {
		return nil, fmt.Errorf("read process record of run %s: %w", l.runID, withoutPath(err))
	}
	if l.record != nil {
		_ = l.record.Close() // read only
	}
	l.record = f
	return parseProcessRecord(data), nil
}

// Resolve appends what a termination did to one entry, on a line of its own even
// after a torn one, and only to the file Segments read.
func (l *LockedRecord) Resolve(entry uint64, outcome ProcessOutcome) error {
	if l.record == nil || !l.lock.held() {
		return errors.New("resolve: the record was not read under the run lock")
	}
	if !outcome.known() {
		return fmt.Errorf("resolve entry %d: unknown outcome %q", entry, outcome)
	}
	data, err := json.Marshal(processLine{Type: resolvedLine, Entry: entry, Outcome: outcome})
	if err == nil {
		err = l.append(append(data, '\n'))
	}
	if err != nil {
		return fmt.Errorf("resolve entry %d of run %s: %w", entry, l.runID, withoutPath(err))
	}
	return nil
}

func (l *LockedRecord) append(line []byte) (err error) {
	f, size, err := l.openSameRecord()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if size+int64(len(line)) > int64(maxProcessLineBytes) {
		return errProcessRecordFull
	}
	n, err := f.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	return err
}

func (l *LockedRecord) openSameRecord() (*os.File, int64, error) {
	read, err := l.record.Stat()
	if err != nil {
		return nil, 0, err
	}
	return openRecordToAppend(l.dir, read)
}

// openRecordToAppend opens the record in dir for appending, with its size, only
// if it is still the file read describes.
func openRecordToAppend(dir string, read os.FileInfo) (*os.File, int64, error) {
	path := filepath.Join(dir, processesFile)
	named, err := lstatProcessFile(dir, path)
	if err != nil {
		return nil, 0, err
	}
	if !os.SameFile(read, named) {
		return nil, 0, errRecordReplaced
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|openPlainFile, 0)
	if err != nil {
		return nil, 0, err
	}
	opened, err := f.Stat()
	if err == nil && !os.SameFile(read, opened) {
		err = errRecordReplaced
	}
	if err != nil {
		return nil, 0, errors.Join(err, f.Close())
	}
	return f, opened.Size(), nil
}

// Close releases the run lock. It is idempotent.
func (l *LockedRecord) Close() error {
	if l.record != nil {
		_ = l.record.Close() // read only
		l.record = nil
	}
	return l.lock.release()
}
