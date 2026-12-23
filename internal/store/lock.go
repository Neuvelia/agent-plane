package store

import (
	"errors"
	"fmt"
	"os"
	"time"
)

const lockFile = "run.lock"

var (
	// ErrRunLocked means another writer already holds the run's lock.
	ErrRunLocked = errors.New("run is locked by another writer; a run directory has exactly one writer")
	// ErrLockUnsupported is returned on platforms without an advisory file lock
	// implementation, so a missing lock is an explicit build-time decision.
	ErrLockUnsupported = errors.New("run locks are not supported on this platform")
)

// runLock is the exclusive advisory lock a writer holds on <run>/run.lock for
// as long as it may still append. The operating system releases it when the
// process dies, which is how a reader tells a live run from an interrupted one.
// The lock file is never read or written, so byte-range locking on Windows
// cannot block readers of events.jsonl.
type runLock struct{ f *os.File }

// acquireRunLock creates path (0600, empty) if needed and takes the exclusive
// lock. With wait it blocks instead of failing on a conflict: the writer owns a
// freshly created run directory, so the only possible holder is a reader's
// momentary shared probe, which must never make a writer fail to start.
func acquireRunLock(path string, wait bool) (*runLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		return nil, fmt.Errorf("create run lock: %w", err)
	}
	held, err := tryLock(f, true, wait)
	if err == nil && held {
		return &runLock{f: f}, nil
	}
	if cerr := f.Close(); cerr != nil {
		err = errors.Join(err, cerr)
	}
	if err != nil {
		return nil, fmt.Errorf("lock run: %w", err)
	}
	return nil, ErrRunLocked
}

// lockRetry bounds how long a writer that lost its lock waits to get it back.
type lockRetry struct {
	attempts int
	pause    func()
}

// defaultLockRetry waits about 2 s. Whoever holds the lock then only probes it,
// or refuses because this runner is alive (ADR-0083 decision 1).
func defaultLockRetry() lockRetry {
	return lockRetry{attempts: 100, pause: func() { time.Sleep(20 * time.Millisecond) }}
}

// reacquireRunLock takes the exclusive lock of a run directory that already has
// a lock file. It never creates one: prune may have removed the directory.
func reacquireRunLock(path string, retry lockRetry) (*runLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open run lock: %w", err)
	}
	for attempt := 1; ; attempt++ {
		held, err := tryLock(f, true, false)
		if err == nil && held {
			return &runLock{f: f}, nil
		}
		if err != nil || attempt >= retry.attempts {
			return nil, errors.Join(ErrRunLocked, err, f.Close())
		}
		retry.pause()
	}
}

// held reports whether this handle still owns the lock.
func (l *runLock) held() bool { return l != nil && l.f != nil }

// release unlocks and closes the lock file. It is idempotent.
func (l *runLock) release() error {
	if l == nil || l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	err := unlock(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// errLockNotRegular means that something else is in place of run.lock.
var errLockNotRegular = errors.New("run lock is not a regular file")

// runLockHeld reports whether a live writer holds path. It opens the file
// read-only and never creates it: a missing file means no live writer (format 0
// runs, or runs from a binary older than the lock). Anything but a regular file
// is an error: opening a FIFO would block, and a symlink names another file.
func runLockHeld(path string) (bool, error) {
	f, err := openRunLock(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open run lock: %w", err)
	}
	acquired, err := tryLock(f, false, false)
	if err == nil && acquired {
		err = unlock(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, fmt.Errorf("probe run lock: %w", err)
	}
	return !acquired, nil
}

func openRunLock(path string) (*os.File, error) {
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, &os.PathError{Op: "open", Path: path, Err: errLockNotRegular}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|openPlainFile, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && !opened.Mode().IsRegular() {
		err = &os.PathError{Op: "open", Path: path, Err: errLockNotRegular}
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}
