package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// The per-run summary snapshot (F3.2 requirement 5) is `<run>/summary.json`:
// the run's Summary plus the size of the log it describes. It is an
// optimisation and never authoritative. The log wins on any disagreement, a
// missing or damaged snapshot only costs a parse, and nothing relies on the
// rename that publishes it being atomic across a crash (requirement 8).
const (
	snapshotFile = "summary.json"
	// maxSnapshotBytes bounds what List will read from an untrusted file.
	maxSnapshotBytes = 64 << 10
)

// snapshotRecord is the stored form: a Summary with the log size it was
// computed from, which is how staleness is detected without reading the log.
type snapshotRecord struct {
	Summary
	// AcceptedTiers is Summary.AcceptedTiers, which only the snapshot encodes.
	// A snapshot written before the field has none and is read as such.
	AcceptedTiers map[string]int `json:"accepted_tiers,omitempty"`
	LogBytes      int64          `json:"log_bytes"`
}

// SnapshotWriteError reports that a run's summary snapshot could not be
// written. It is never fatal: the snapshot is rebuildable from the log.
type SnapshotWriteError struct {
	RunID string
	Err   error
}

func (e *SnapshotWriteError) Error() string {
	return fmt.Sprintf("write summary snapshot of run %s: %v", e.RunID, e.Err)
}

func (e *SnapshotWriteError) Unwrap() error { return e.Err }

// SnapshotError reports the outcome of writing this run's snapshot at its
// terminal event; nil before that event and when it succeeded. The run result
// is unaffected by it.
func (w *Writer) SnapshotError() error { return w.snapshotErr }

// writeSnapshot publishes the snapshot of the log written so far. It runs after
// the terminal event's sync, while the writer still holds the run lock.
func (w *Writer) writeSnapshot() error {
	if w.runDir == "" {
		return nil // this writer created no run directory, so there is nothing to describe
	}
	return writeSnapshotFile(w.store.ops(), w.runDir, w.summary, w.logBytes)
}

// snapshotTempPath names a temporary file in dir that no other writer shares:
// concurrent listings in one server rewrite the same stale snapshot, and a
// shared name would let one writer's cleanup delete the other's file.
func snapshotTempPath(dir string) (string, error) {
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("name temporary file: %w", err)
	}
	return filepath.Join(dir, fmt.Sprintf("%s.%d.%x.tmp", snapshotFile, os.Getpid(), random)), nil
}

// replaceAttempts bounds how often publishing the snapshot, or reading
// store.json, is retried when the target is momentarily busy (Windows only, see
// transientReplaceError).
// The snapshot is rebuildable from the log, so running out of attempts leaves
// the previous snapshot in place and is reported, never fatal. The backoff
// totals at most ~1.2 s; at a terminal event this runs under the run lock and
// delays the return of that Append.
const replaceAttempts = 50

// replaceRetry decides which failures around a replace are worth another attempt and how
// to wait before it; a seam so the bounded retry is testable on every OS.
type replaceRetry struct {
	transient func(error) bool
	sleep     func(time.Duration)
}

// replaceSnapshot renames temp over target, retrying a bounded number of times
// while the failure is a transient sharing error.
func replaceSnapshot(fs fsOps, temp, target string, retry replaceRetry) error {
	return retry.do(func() error { return fs.Rename(temp, target) })
}

// do runs operation until it succeeds, fails for good or used up its attempts.
func (r replaceRetry) do(operation func() error) error {
	for attempt := 1; ; attempt++ {
		err := operation()
		if err == nil || !r.transient(err) || attempt == replaceAttempts {
			return err
		}
		r.sleep(time.Duration(attempt) * time.Millisecond)
	}
}

// writeSnapshotFile writes the snapshot to a uniquely named temporary file in
// the run directory, syncs it, and renames it into place. A snapshot larger than
// a reader accepts is not written: every listing would write it and sync it
// again. Whatever summary.json is already there stays; it is trusted only while
// its log_bytes equals the size of the log, as before.
func writeSnapshotFile(fs fsOps, dir string, summary Summary, logBytes int64) error {
	data, err := json.Marshal(snapshotRecord{Summary: summary, AcceptedTiers: summary.AcceptedTiers, LogBytes: logBytes})
	if err != nil {
		return &SnapshotWriteError{RunID: summary.RunID, Err: fmt.Errorf("encode: %w", err)}
	}
	data = append(data, '\n')
	if len(data) > maxSnapshotBytes {
		return nil
	}
	temp, err := snapshotTempPath(dir)
	if err != nil {
		return &SnapshotWriteError{RunID: summary.RunID, Err: err}
	}
	err = fs.WriteFileSync(temp, data)
	if err == nil {
		retry := replaceRetry{transient: transientReplaceError, sleep: time.Sleep}
		err = replaceSnapshot(fs, temp, filepath.Join(dir, snapshotFile), retry)
	}
	if err == nil {
		return nil
	}
	if removeErr := os.Remove(temp); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		err = errors.Join(err, removeErr)
	}
	return &SnapshotWriteError{RunID: summary.RunID, Err: err}
}

// terminalStatus reports whether status is a run_finished status, as opposed to
// the states a reader derives for a log with no terminal event.
func terminalStatus(status string) bool {
	switch status {
	case "", StatusRunning, StatusInterrupted, StatusCorrupt, StatusUnsupported:
		return false
	}
	return true
}

// trustedSnapshot returns the run's snapshot only when it can be believed
// without reading the log: it belongs to this run, describes a finished and
// complete log, and its recorded size equals the log's current size. Anything
// else, including an unreadable or oversized file, means "parse the log".
func (s Store) trustedSnapshot(runID string) (Summary, bool) {
	dir := filepath.Join(s.Dir, runID)
	data, err := readPlain(filepath.Join(dir, snapshotFile), maxSnapshotBytes)
	if err != nil {
		return Summary{}, false
	}
	info, err := os.Lstat(filepath.Join(dir, eventsFile))
	if err != nil || !info.Mode().IsRegular() {
		return Summary{}, false
	}
	return believeSnapshot(data, runID, info.Size())
}

// believeSnapshot decodes a snapshot and accepts it only when it describes the
// finished log of runID with exactly logSize bytes.
func believeSnapshot(data []byte, runID string, logSize int64) (Summary, bool) {
	var record snapshotRecord
	if json.Unmarshal(data, &record) != nil || record.LogBytes != logSize {
		return Summary{}, false
	}
	if record.RunID != runID || !snapshotWorthy(record.Summary) {
		return Summary{}, false
	}
	record.Summary.AcceptedTiers = record.AcceptedTiers
	return record.Summary, true
}

// snapshotWorthy reports whether a summary describes a finished, complete,
// readable log, the only kind a snapshot may stand in for.
func snapshotWorthy(summary Summary) bool {
	return terminalStatus(summary.Status) && !summary.Truncated && summary.Error == "" &&
		summary.EventCount > 0 && summary.LastSequence > 0 && summary.GraphID != "" && summary.FinishedAt != nil &&
		summary.MaxSchema <= events.SchemaVersion
}

// refreshSnapshot rewrites a stale or missing snapshot from a parsed log. It is
// best effort: it is skipped while a writer holds the run lock so it cannot race
// the writer's own snapshot, and a failure (a read-only store, a reader holding
// the file on Windows) is reported through SnapshotWarn and never fails List.
func (s Store) refreshSnapshot(runID string, summary Summary) {
	if !snapshotWorthy(summary) {
		return
	}
	dir := filepath.Join(s.Dir, runID)
	live, err := runLockHeld(filepath.Join(dir, lockFile))
	if err != nil && !errors.Is(err, ErrLockUnsupported) {
		s.warnSnapshot(runID, err)
		return
	}
	if live {
		return
	}
	info, err := os.Lstat(filepath.Join(dir, eventsFile))
	if err != nil {
		s.warnSnapshot(runID, err)
		return
	}
	if err := writeSnapshotFile(s.ops(), dir, summary, info.Size()); err != nil {
		s.warnSnapshot(runID, err)
	}
}

func (s Store) warnSnapshot(runID string, err error) {
	if s.SnapshotWarn != nil {
		s.SnapshotWarn(runID, err)
	}
}
