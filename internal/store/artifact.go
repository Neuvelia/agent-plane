package store

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// The local artifact store (F3.5, ADR-0074 proposed). An artifact is a file in
// <store>/<run_id>/artifacts/ named by the SHA-256 of its bytes in lower-case
// hex; its artifact id is "sha256-<hex>". This file is the writer; artifact_read.go
// is the reader. Nothing here emits events and the runtime never imports it: a
// later task reaches it through a consumer-owned port wired in cmd/tarmind.

const (
	artifactsDir      = "artifacts"
	artifactTempStart = ".tmp-"
	artifactIDPrefix  = "sha256-"
	// MaxArtifactBytes is the most one artifact stores (F3.5 requirement 6).
	MaxArtifactBytes int64 = 64 << 20
	// MaxRunArtifactBytes is the most one run stores in unique artifact files.
	MaxRunArtifactBytes int64 = 256 << 20
	artifactBufferBytes       = 64 << 10
)

var artifactIDPattern = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`)

// ValidArtifactID reports whether id can name an artifact file. Ids come from
// untrusted request paths, so nothing else is accepted.
func ValidArtifactID(id string) bool { return artifactIDPattern.MatchString(id) }

// ArtifactID returns the artifact id for a lower-case hex SHA-256.
func ArtifactID(sha256Hex string) string { return artifactIDPrefix + sha256Hex }

// Artifacts writes the artifacts of one run. It is safe for concurrent use:
// parallel streams of one run share the per-run byte reservation under one lock.
type Artifacts struct {
	runDir      string
	maxArtifact int64
	maxRun      int64
	syncDir     func(path string) error // flushes a directory entry; a test hook replaces it
	mu          sync.Mutex
	reserved    int64
}

// OpenArtifacts returns the artifact writer of a run. Call it once per run and
// share the result between attempts and nodes: each value has its own run
// budget, so two calls for one run get two budgets. The artifacts already stored
// count towards it, so a resumed run does not get a new budget (F3.3); a
// directory that cannot be read is an error, never zero bytes. It creates
// nothing: the artifacts directory appears with the first stored byte, so a run
// that keeps no artifact has no directory. The run directory is not required to
// exist yet.
func (s Store) OpenArtifacts(runID string) (*Artifacts, error) {
	if !ValidRunID(runID) {
		return nil, fmt.Errorf("invalid run id %q", runID)
	}
	runDir := filepath.Join(s.Dir, runID)
	stored, err := storedArtifactBytes(filepath.Join(runDir, artifactsDir))
	if err != nil {
		return nil, fmt.Errorf("count the stored artifacts of run %s: %w", runID, err)
	}
	return &Artifacts{
		reserved:    stored,
		runDir:      runDir,
		maxArtifact: MaxArtifactBytes,
		maxRun:      MaxRunArtifactBytes,
		syncDir:     syncDir,
	}, nil
}

// storedArtifactBytes is the size of the regular files in dir that are named
// like an artifact; temporary files and anything else do not count.
func storedArtifactBytes(dir string) (int64, error) {
	entries, err := readArtifactsDir(dir)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		if !e.Type().IsRegular() || !ValidArtifactID(ArtifactID(e.Name())) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since it was listed
		}
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

// ArtifactResult describes a finished stream. Stored is false when no file
// exists: an empty stream, a stream that started with no room left in the run, or a
// write failure (which Finish also returns as an error). ID and SHA256 are set
// only when Stored. Omitted counts bytes received but not stored.
type ArtifactResult struct {
	ID        string
	SHA256    string
	Size      int64
	Stored    bool
	Truncated bool
	Omitted   int64
}

// ArtifactStream is one artifact being written. It is not safe for concurrent
// use; use one stream per goroutine.
type ArtifactStream struct {
	owner    *Artifacts
	file     *os.File
	buf      *bufio.Writer
	hash     hash.Hash
	stored   int64 // bytes accepted into the file
	received int64
	err      error
	done     bool // set by Finish and Abort; the stream is then closed
}

// errStreamClosed is returned for a Write or Finish after Finish or Abort.
var errStreamClosed = errors.New("artifact stream is closed")

// Begin starts a stream. Nothing touches the disk until a byte has room.
func (a *Artifacts) Begin() *ArtifactStream {
	return &ArtifactStream{owner: a, hash: sha256.New()}
}

// reserve grants up to want bytes of the run budget.
func (a *Artifacts) reserve(want int64) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	room := a.maxRun - a.reserved
	if room < 0 {
		room = 0
	}
	if want > room {
		want = room
	}
	a.reserved += want
	return want
}

func (a *Artifacts) release(n int64) {
	a.mu.Lock()
	a.reserved -= n
	a.mu.Unlock()
}

// Write stores as much of p as the per-artifact and per-run caps allow and
// counts the rest as omitted. It reports len(p) when the only loss is a cap, so a
// caller streaming process output is never told to stop; a disk error is
// returned and latched, and the stream stores nothing more.
func (s *ArtifactStream) Write(p []byte) (int, error) {
	if s.done {
		return 0, errStreamClosed
	}
	if s.err != nil {
		return 0, s.err
	}
	// A duplicate can release run budget between writes. Once a byte is
	// omitted, storing later chunks would splice a gap into the log.
	truncated := s.received > s.stored
	s.received += int64(len(p))
	if truncated {
		return len(p), nil
	}
	want := int64(len(p))
	if room := s.owner.maxArtifact - s.stored; want > room {
		want = room
	}
	if want <= 0 {
		return len(p), nil
	}
	granted := s.owner.reserve(want)
	if granted == 0 {
		return len(p), nil
	}
	if err := s.append(p[:granted]); err != nil {
		s.owner.release(granted)
		s.err = err
		return 0, err
	}
	s.stored += granted
	return len(p), nil
}

func (s *ArtifactStream) append(p []byte) error {
	if s.file == nil {
		f, err := s.owner.createTemp()
		if err != nil {
			return err
		}
		s.file, s.buf = f, bufio.NewWriterSize(f, artifactBufferBytes)
	}
	if _, err := s.buf.Write(p); err != nil {
		return err
	}
	s.hash.Write(p)
	return nil
}

// createTemp makes artifacts/ when it is missing and refuses a symlink or a
// non-directory in its place, then creates a 0600 temp file in it.
func (a *Artifacts) createTemp() (*os.File, error) {
	dir := filepath.Join(a.runDir, artifactsDir)
	if err := a.ensureDir(dir); err != nil {
		return nil, err
	}
	for range 8 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, fmt.Errorf("name temporary artifact file: %w", err)
		}
		name := artifactTempStart + hex.EncodeToString(random[:])
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return f, recheckDir(dir, f)
	}
	return nil, errors.New("cannot create a unique temporary artifact file")
}

// ensureDir creates artifacts/ when it is missing and syncs the run directory,
// so the entry of a file renamed into it later survives power loss with it.
func (a *Artifacts) ensureDir(dir string) error {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(dir, dirMode); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return nil // a concurrent stream made it; recheckDir vets it after the create
			}
			return err
		}
		return a.syncDir(a.runDir)
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s is not a plain directory", artifactsDir)
	}
	return nil
}

// Abort discards the stream's temporary file and returns its reservation. After
// Finish or a second Abort it does nothing, so it is safe to defer as a safety net.
func (s *ArtifactStream) Abort() {
	if s.done {
		return
	}
	s.done = true
	s.cleanup()
}

func (s *ArtifactStream) cleanup() {
	s.discard()
	s.owner.release(s.stored)
	s.stored = 0
}

func (s *ArtifactStream) discard() {
	if s.file == nil {
		return
	}
	name := s.file.Name()
	_ = s.file.Close()
	_ = os.Remove(name)
	s.file, s.buf = nil, nil
}

// Finish seals the stream: the bytes are synced, then renamed to their content
// address. An identical file already in the run is kept and the temporary file
// is discarded, so a duplicate costs no run budget. After a write failure it
// removes the temporary file and returns that failure.
func (s *ArtifactStream) Finish() (ArtifactResult, error) {
	if s.done {
		return ArtifactResult{}, errStreamClosed
	}
	s.done = true
	res := ArtifactResult{Truncated: s.stored < s.received, Omitted: s.received - s.stored}
	if s.err != nil {
		s.cleanup()
		res.Truncated, res.Omitted = true, s.received
		return res, s.err
	}
	if s.file == nil {
		return res, nil
	}
	sum := hex.EncodeToString(s.hash.Sum(nil))
	if err := s.seal(sum); err != nil {
		s.cleanup()
		res.Truncated, res.Omitted = true, s.received
		return res, err
	}
	res.ID, res.SHA256, res.Size, res.Stored = ArtifactID(sum), sum, s.stored, true
	return res, nil
}

func (s *ArtifactStream) seal(sum string) error {
	if err := s.buf.Flush(); err != nil {
		return err
	}
	if err := s.file.Sync(); err != nil {
		return err
	}
	temp := s.file.Name()
	err := s.file.Close()
	s.file, s.buf = nil, nil
	if err != nil {
		_ = os.Remove(temp)
		return err
	}
	return s.owner.publish(temp, sum, s.stored)
}

// publish renames temp to its final name under the run lock. When the final
// name already holds a regular file of the same size the temp file is removed
// (no rename onto a file a reader may hold open) and the reservation released.
// The directory is synced before publish returns, so the caller announces only a
// durable file (the event follows the rename); when that sync fails the new file
// is removed again: no other stream can share it yet, since a duplicate would
// have found it under this lock.
func (a *Artifacts) publish(temp, sum string, size int64) error {
	final := filepath.Join(filepath.Dir(temp), sum)
	a.mu.Lock()
	defer a.mu.Unlock()
	if info, err := os.Lstat(final); err == nil && info.Mode().IsRegular() && info.Size() == size {
		_ = os.Remove(temp)
		a.reserved -= size
		return nil
	}
	if err := os.Rename(temp, final); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if err := a.syncDir(filepath.Dir(final)); err != nil {
		_ = os.Remove(final)
		return err
	}
	return nil
}

// recheckDir narrows the window between the directory check and the file
// creation: if artifacts/ became a link meanwhile, the new file is removed.
// A swap after this check is not detectable here; the store is user-owned (0700).
func recheckDir(dir string, f *os.File) error {
	info, err := os.Lstat(dir)
	if err == nil && info.IsDir() {
		return nil
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	if err == nil {
		err = fmt.Errorf("%s is not a plain directory", artifactsDir)
	}
	return err
}

// ListArtifactFiles returns the ids of the complete artifact files of a run.
// Temporary files and anything not named like a content address (an orphan of
// a killed writer included) are ignored.
func (s Store) ListArtifactFiles(runID string) ([]string, error) {
	if !ValidRunID(runID) {
		return nil, fmt.Errorf("invalid run id %q", runID)
	}
	entries, err := readArtifactsDir(filepath.Join(s.Dir, runID, artifactsDir))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		id := ArtifactID(e.Name())
		// the temp-name test is explicit so it survives a change of the id pattern
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), artifactTempStart) && ValidArtifactID(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// readArtifactsDir lists dir; a missing or non-plain directory has no entries.
func readArtifactsDir(dir string) ([]os.DirEntry, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	return os.ReadDir(dir)
}
