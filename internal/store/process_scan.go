package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// The read-only view of the store that the orphan reports need (ADR-0083
// decision 4). Nothing here writes, so it does not use List, which refreshes
// summary snapshots.

// ErrNoRun means the store holds no run directory of that ID.
var ErrNoRun = errors.New("no such run in the store")

// RunIDs lists the run directories in name order. A missing store has none.
func (s Store) RunIDs() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read store directory: %w", err)
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() && ValidRunID(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

// CheckRun returns ErrNoRun unless runID names a run directory.
func (s Store) CheckRun(runID string) error {
	if !ValidRunID(runID) {
		return fmt.Errorf("invalid run ID %q", runID)
	}
	info, err := os.Lstat(filepath.Join(s.Dir, runID))
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return fmt.Errorf("run %s: %w", runID, ErrNoRun)
	}
	if err != nil {
		return fmt.Errorf("run %s: %w", runID, withoutPath(err))
	}
	return nil
}

// RunLocked reports whether a writer holds the run lock. Its errors carry no
// path.
func (s Store) RunLocked(runID string) (bool, error) {
	if !ValidRunID(runID) {
		return false, fmt.Errorf("invalid run ID %q", runID)
	}
	held, err := runLockHeld(filepath.Join(s.Dir, runID, lockFile))
	if errors.Is(err, ErrLockUnsupported) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("probe the lock of run %s: %w", runID, withoutPath(err))
	}
	return held, nil
}

// Status is the status List would report for one run, without writing the
// snapshot back. It is empty for a run that is still being created.
func (s Store) Status(runID string) string {
	if summary, ok := s.trustedSnapshot(runID); ok {
		return summary.Status
	}
	summary, _ := s.summaryFromLog(runID)
	return summary.Status
}
