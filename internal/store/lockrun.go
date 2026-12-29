package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LockRun takes the exclusive lock of a run, so that no writer, a resume
// included, can start on it until release is called. It never waits:
// ErrRunLocked means that the lock is held. Its errors carry no path.
func (s Store) LockRun(runID string) (release func() error, err error) {
	if err := s.CheckRun(runID); err != nil {
		return nil, err
	}
	path := filepath.Join(s.Dir, runID, lockFile)
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = errLockNotRegular
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("lock run %s: %w", runID, withoutPath(err))
	}
	lock, err := acquireRunLock(path, false)
	if errors.Is(err, ErrRunLocked) {
		return nil, ErrRunLocked
	}
	if err != nil {
		return nil, fmt.Errorf("lock run %s: %w", runID, withoutPath(err))
	}
	return lock.release, nil
}
