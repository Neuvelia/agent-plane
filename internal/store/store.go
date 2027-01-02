// Package store persists runs as an append-only JSONL event log plus a copy of
// the executed graph (ADR-0019). It adds no data beyond what the emitter has
// already redacted, and it has no index: listing scans the directory.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/privatedir"
)

const (
	eventsFile = "events.jsonl"
	graphFile  = "graph.yaml"
	// creatingPrefix names a run directory under construction; it is not a
	// valid run ID, so listing and reading ignore it.
	creatingPrefix = ".creating-"
	dirMode        = 0o700
	fileMode       = 0o600
)

// Status values reported for a stored run. A log without a terminal event is
// "running" while a writer holds its run lock and "interrupted" otherwise.
const (
	StatusRunning     = "running"
	StatusInterrupted = "interrupted"
	StatusCorrupt     = "corrupt"
	// StatusUnsupported marks a run written with a newer event schema than this
	// build decodes; its files are never modified.
	StatusUnsupported = "unsupported"
)

// ErrRunStarting means a live writer has created the run but has not yet made
// its first event durable; the run cannot be shown yet and is not corrupt.
var ErrRunStarting = errors.New("run is starting: no durable event yet")

// UnsupportedSchemaError reports an event from a schema newer than this build.
type UnsupportedSchemaError struct{ Version int }

func (e *UnsupportedSchemaError) Error() string {
	return fmt.Sprintf("unsupported event schema version %d (this build reads up to %d); upgrade tarmind to read this run", e.Version, events.SchemaVersion)
}

var runIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidRunID reports whether id can name a run directory. Run IDs come from
// untrusted request paths and directory listings, so nothing else is accepted.
func ValidRunID(id string) bool { return runIDPattern.MatchString(id) }

// Store is a directory of run directories.
type Store struct {
	Dir string
	// SnapshotWarn, when set, receives the failure of a best-effort snapshot
	// rewrite made while listing (an unwritable store, a sharing violation). A
	// snapshot is rebuildable, so such a failure never fails the listing; nil
	// means the caller does not want to hear about it.
	SnapshotWarn func(runID string, err error)
	fs           fsOps
	parsed       func(runID string)  // test hook: called for every log List parses
	afterLstat   func()              // test hook: runs in OpenArtifact and ReadProcesses between Lstat and Open
	lockPause    func(time.Duration) // test hook: waits between Reopen's lock attempts
	afterVerify  func()              // test hook: runs in ReadArtifact between the check and the read
	// statManifest is a test hook: how Proceed looks for the launch manifest.
	statManifest func(string) (os.FileInfo, error)
	// inspectedAll is a test hook: runs after Inspect has read every run and
	// before it looks again for runs removed meanwhile.
	inspectedAll func()
}

// fsOps is the set of filesystem operations a run creation performs, in the
// order the writer issues them; a seam for fault injection and order tests.
type fsOps interface {
	MkdirAll(path string) error
	Mkdir(path string) error
	WriteFileSync(path string, data []byte) error
	CreateLog(path string) (logFile, error)
	SyncDir(path string) error
	Rename(oldPath, newPath string) error
	RemoveAll(path string) error
}

func (s Store) ops() fsOps {
	if s.fs != nil {
		return s.fs
	}
	return osFS{}
}

type osFS struct{}

func (osFS) MkdirAll(path string) error { return privatedir.MkdirAll(path) }
func (osFS) Mkdir(path string) error    { return os.Mkdir(path, dirMode) }
func (osFS) SyncDir(path string) error  { return syncDir(path) }

func (osFS) Rename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

func (osFS) RemoveAll(path string) error { return os.RemoveAll(path) }

func (osFS) WriteFileSync(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (osFS) CreateLog(path string) (logFile, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, fileMode)
}

// Summary describes one stored run without loading its whole log.
type Summary struct {
	RunID   string `json:"run_id"`
	GraphID string `json:"graph_id"`
	// GraphVersion is the semantic version hash of the executed graph, taken
	// from the first event; empty for an unreadable run.
	GraphVersion string    `json:"graph_version,omitempty"`
	StartedAt    time.Time `json:"started_at"`
	// RepoName, RepoBranch, RepoCommit and RuntimeVersion come from the
	// run_started payload (F2.9, F3.6); empty when it did not record them.
	// RuntimeVersion is the version that started the run: a resume by another
	// version is recorded in run_resumed and does not change it.
	RepoName       string `json:"repo_name,omitempty"`
	RepoID         string `json:"repo_id,omitempty"`
	RepoBranch     string `json:"repo_branch,omitempty"`
	RepoCommit     string `json:"repo_commit,omitempty"`
	RuntimeVersion string `json:"runtime_version,omitempty"`
	// FinishedAt is the timestamp of the run_finished event; nil for a run that
	// has none. Retention measures a run's age from it (F3.2 requirement 7).
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Status     string     `json:"status"`
	// ResumeCount is how many run_resumed events the log holds (F3.3 FR8).
	ResumeCount int  `json:"resume_count,omitempty"`
	EventCount  int  `json:"event_count"`
	Truncated   bool `json:"truncated,omitempty"`
	// LastSequence is the sequence of the last durable event; MinSchema and
	// MaxSchema bound the event schema versions present in the log.
	LastSequence uint64 `json:"last_sequence,omitempty"`
	MinSchema    int    `json:"min_schema,omitempty"`
	MaxSchema    int    `json:"max_schema,omitempty"`
	// InterruptedAtSequence is the last durable sequence of a run that has no
	// terminal event and no live writer.
	InterruptedAtSequence uint64 `json:"interrupted_at_sequence,omitempty"`
	// Error explains a run that cannot be read or was stopped; Status is
	// "corrupt" for an unreadable log.
	Error string `json:"error,omitempty"`
	// AcceptedTiers maps each node whose result was accepted in a loop with
	// tiers to the 1-based tier that accepted it (F1.6b). It is stored in
	// summary.json only: the tag keeps it out of the API and `runs list --json`.
	AcceptedTiers map[string]int `json:"-"`
	// tierAttempts is the reduction state behind AcceptedTiers.
	tierAttempts map[events.NodeRunID]tierAttempt
}

// Record is a fully read run.
type Record struct {
	Summary Summary
	Graph   []byte
	Events  []events.Event
}

// Writer appends one run's events. The run directory is created from the first
// event's run ID so the store never invents an identifier of its own.
type Writer struct {
	store Store
	graph []byte
	file  logFile
	lock  *runLock
	err   error
	// summary and logBytes describe the log written so far; they become the
	// run's snapshot at the terminal event. snapshotErr is that write's outcome.
	summary     Summary
	logBytes    int64
	snapshotErr error
	// runDir is the run directory this writer created; empty until then. The
	// snapshot belongs to that directory and to nothing else.
	runDir string
	// reopened marks a writer that continues an existing log (reopen.go);
	// resumesBefore is the resume count it started from.
	reopened      bool
	resumesBefore int
	// processes is the owned-process record (ADR-0083); nil without one.
	processes *ProcessRecord
	// launch is the launch context of a resumable run (F3.3); nil without one.
	launch *launchRecord
}

// logFile is the part of *os.File the writer needs; a seam for fault injection.
type logFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// NewWriter returns a Writer that will persist graph (the exact definition
// bytes that were executed) next to the log. Nothing touches disk until the
// first Append.
func (s Store) NewWriter(graph []byte) *Writer {
	return &Writer{store: s, graph: append([]byte(nil), graph...)}
}

// Append writes one event as one line. Lifecycle facts are fsynced before it
// returns; log and progress chunks are written but synced with the next
// lifecycle fact, so a killed process never loses a lifecycle fact it
// acknowledged but may lose trailing log chunks (ADR-0019).
func (w *Writer) Append(e events.Event) error {
	if err := w.admit(e); err != nil {
		return err
	}
	if w.file == nil {
		if err := w.open(e); err != nil {
			return w.fail(err)
		}
	} else if w.reopened && w.beforeFirstEvent() {
		// The new runner is in the record before run_resumed is in the log.
		w.processes.continueIn(w.runDir)
	}
	line, err := json.Marshal(e)
	if err != nil {
		return w.fail(fmt.Errorf("encode event: %w", err))
	}
	line = append(line, '\n')
	n, err := w.file.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return w.fail(fmt.Errorf("write event log: %w", err))
	}
	w.logBytes += int64(len(line))
	w.summary.EventCount++
	terminal := w.summary.observe(e)
	if !events.IsProgress(e.Type) {
		if err := w.file.Sync(); err != nil {
			return w.fail(fmt.Errorf("sync event log: %w", err))
		}
	}
	if terminal {
		w.snapshotErr = w.writeSnapshot()
	}
	return nil
}

// fail latches err and releases the run lock: a writer that can never append
// again must not make its run look live. The process record ends first, because
// it may only be written under that lock.
func (w *Writer) fail(err error) error {
	w.err = err
	w.processes.logFailed(w.summary.RunID)
	if lerr := w.lock.release(); lerr != nil {
		w.err = errors.Join(err, lerr)
	}
	return w.err
}

func (w *Writer) open(first events.Event) error {
	id := string(first.RunID)
	if !ValidRunID(id) {
		return fmt.Errorf("refusing to store run with invalid ID %q", id)
	}
	w.summary = Summary{RunID: id}
	w.runDir = filepath.Join(w.store.Dir, id)
	fs := w.store.ops()
	if err := w.store.createDir(); err != nil {
		return err
	}
	if err := w.store.ensureFormat(); err != nil {
		return err
	}
	dir := filepath.Join(w.store.Dir, id)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("create run directory: %w", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat run directory: %w", err)
	}
	build := dir
	if publishByRename {
		build = filepath.Join(w.store.Dir, creatingPrefix+id)
	}
	if err := fs.Mkdir(build); err != nil {
		return fmt.Errorf("create run directory: %w", err)
	}
	f, err := w.populate(fs, build, id)
	if err == nil && build != dir {
		if err = fs.Rename(build, dir); err != nil {
			err = fmt.Errorf("publish run directory: %w", err)
		}
	}
	if err == nil {
		if err = fs.SyncDir(w.store.Dir); err != nil {
			err = fmt.Errorf("sync store directory: %w", err)
		}
	}
	if err != nil {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
		return errors.Join(err, w.discardCreation(build, dir))
	}
	w.file = f
	return nil
}

// discardCreation cleans up after a failed creation. A directory that already has
// its final name stays, but keeps no private file of a resumable run.
func (w *Writer) discardCreation(build, dir string) error {
	if build == dir {
		return w.launch.discard(dir)
	}
	_, err := os.Lstat(build)
	if errors.Is(err, os.ErrNotExist) { // already renamed to dir
		return w.launch.discard(dir)
	}
	return os.RemoveAll(build)
}

// populate fills a run directory that no reader can list yet: the lock first, so
// that nothing is ever visible without a holder, then the process record (which
// cannot fail the creation), graph.yaml, the launch context of a resumable run
// and the log.
func (w *Writer) populate(fs fsOps, dir, id string) (logFile, error) {
	lock, err := acquireRunLock(filepath.Join(dir, lockFile), true)
	if err != nil {
		return nil, fmt.Errorf("lock run %s: %w", id, err)
	}
	w.lock = lock
	w.processes.create(dir, w.runDir)
	if err := fs.WriteFileSync(filepath.Join(dir, graphFile), w.graph); err != nil {
		return nil, fmt.Errorf("write graph snapshot: %w", err)
	}
	if err := w.launch.write(fs, dir, id); err != nil {
		return nil, err
	}
	f, err := fs.CreateLog(filepath.Join(dir, eventsFile))
	if err != nil {
		return nil, fmt.Errorf("create event log: %w", err)
	}
	if err := fs.SyncDir(dir); err != nil {
		return f, fmt.Errorf("sync run directory: %w", err)
	}
	return f, nil
}

// Durability scope: a lifecycle event is fsynced before Append returns, so it
// survives the process being killed. Creation is ordered graph.yaml (synced),
// event log, run directory, then the store directory, so after power loss a run
// directory is either absent or has its graph snapshot. Where a directory can be
// renamed while files in it are open (not Windows) the run is built under a
// hidden name and renamed into place, so a lister never sees a half-created
// run; on Windows it is built in place and a locked run without a first event
// is listed as starting, not corrupt. Directory sync is a no-op on Windows
// (syncdir_windows.go); the log itself still is synced.

// Close flushes and closes the log and ends the process record, whose problems
// are not part of the result. It is safe to call without any Append.
func (w *Writer) Close() error {
	// Runs last, with the run lock released.
	defer w.processes.awaitNotice()
	if w.file == nil {
		w.closeProcesses()
		return w.err
	}
	err := w.file.Sync()
	if cerr := w.file.Close(); err == nil {
		err = cerr
	}
	w.file = nil
	w.closeProcesses()
	if lerr := w.lock.release(); err == nil {
		err = lerr
	}
	if w.err != nil {
		return w.err
	}
	return err
}

// Check fails early when the directory cannot hold runs, so an unwritable
// store is a preflight error rather than a mid-run failure.
func (s Store) Check() error {
	if err := s.createDir(); err != nil {
		return err
	}
	if _, err := s.ReadFormat(); err != nil {
		return err
	}
	probe, err := os.CreateTemp(s.Dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("store directory is not writable: %w", err)
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		return fmt.Errorf("close store probe: %w", err)
	}
	return os.Remove(name)
}
