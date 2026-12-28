package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// ErrProcessRecordUnsafe means processes.jsonl is not a plain file of at most
// 4 MiB in a plain run directory, so nothing in it is used.
var ErrProcessRecordUnsafe = errors.New("process record is not a regular file within its size limit")

// ProcessSegment is what one runner recorded about one execution of a run.
type ProcessSegment struct {
	// Runner is nil when its line is missing or malformed.
	Runner  *ProcessRunner
	Entries []ProcessEntry
	// Complete is false when the runner stopped recording, a line cannot be
	// understood, or the format version is unknown: other processes may exist.
	Complete bool
	// Closed means the runner was done with the run and something may be left.
	Closed bool
}

// ProcessRunner is the recorded runner of a segment.
type ProcessRunner struct {
	// Version may be newer than ProcessRecordVersion; nothing in such a segment
	// can be verified.
	Version int
	PID     int
	// Host and StartTime are nil when the runner could not read them.
	Host      *proctree.Host
	StartTime *uint64
}

// ProcessEntry is one recorded process.
type ProcessEntry struct {
	Number uint64
	Kind   ProcessKind
	NodeID string
	// Identity is nil when the process may have been started but was not
	// identified.
	Identity *proctree.Identity
	Ended    bool
	// Resolved is empty until an explicit termination reports its outcome.
	Resolved ProcessOutcome
}

// Settled means the record says the process is over: ended, or resolved with any
// outcome but leaked. A leaked group was not stopped.
func (e ProcessEntry) Settled() bool {
	return e.Ended || (e.Resolved != "" && e.Resolved != ProcessLeaked)
}

// ReadProcesses reads the owned-process record of a run. A run without one gives
// an error that is os.ErrNotExist. The file is untrusted: a line that cannot be
// understood is dropped and makes its segment incomplete, never an error. Reading
// changes nothing and takes no lock, so the record of a running run may end in
// the middle of a line.
func (s Store) ReadProcesses(runID string) ([]ProcessSegment, error) {
	if !ValidRunID(runID) {
		return nil, fmt.Errorf("invalid run ID %q", runID)
	}
	f, data, err := s.openProcessFile(filepath.Join(s.Dir, runID))
	if err != nil {
		return nil, fmt.Errorf("read process record of run %s: %w", runID, withoutPath(err))
	}
	_ = f.Close() // read only
	return parseProcessRecord(data), nil
}

func parseProcessRecord(data []byte) []ProcessSegment {
	p := processParser{entries: map[uint64]entryPlace{}}
	for len(data) > 0 {
		line, rest, terminated := bytes.Cut(data, []byte{'\n'})
		p.add(line, terminated)
		data = rest
	}
	p.current() // an empty file is a record whose runner line is missing
	return p.segments
}

// openProcessFile reads the record and returns it open, so that the caller can
// later tell that very file from another one. It refuses anything but a regular
// file, before and after the open.
func (s Store) openProcessFile(dir string) (*os.File, []byte, error) {
	path := filepath.Join(dir, processesFile)
	named, err := lstatProcessFile(dir, path)
	if err != nil {
		return nil, nil, err
	}
	if s.afterLstat != nil {
		s.afterLstat()
	}
	f, err := os.OpenFile(path, os.O_RDONLY|openPlainFile, 0)
	if err != nil {
		return nil, nil, err
	}
	data, err := readOpenedRecord(f, named)
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, data, nil
}

func readOpenedRecord(f *os.File, named os.FileInfo) ([]byte, error) {
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(named, opened) {
		return nil, ErrProcessRecordUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProcessRecordBytes+1))
	if err == nil && len(data) > maxProcessRecordBytes {
		err = ErrProcessRecordUnsafe
	}
	return data, err
}

// lstatProcessFile follows a symlink neither in place of the run directory nor in
// place of the file.
func lstatProcessFile(dir, path string) (os.FileInfo, error) {
	run, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !run.IsDir() {
		return nil, ErrProcessRecordUnsafe
	}
	named, err := os.Lstat(path)
	if err == nil && !named.Mode().IsRegular() {
		err = ErrProcessRecordUnsafe
	}
	return named, err
}

// withoutPath keeps the cause of a file error and drops the path.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

// processParser rebuilds segments from lines.
type processParser struct {
	segments []ProcessSegment
	entries  map[uint64]entryPlace // numbers rise over the whole file
	last     uint64
	// damaged is set by a line that was dropped. A runner stops recording after a
	// failed write, so a new entry after one belongs to a runner whose own line
	// was lost, not to the runner before it.
	damaged bool
}

type entryPlace struct{ segment, index int }

func (p *processParser) add(text []byte, terminated bool) {
	if len(text) == 0 {
		p.drop() // not decoded: a hostile file can hold millions of them
		return
	}
	var line processLine
	if err := json.Unmarshal(text, &line); err == nil && terminated && line.valid() && p.apply(line) {
		return
	}
	if line.Type == runnerLine {
		p.begin(nil)
		return
	}
	p.drop()
}

// drop notes a line that cannot be used.
func (p *processParser) drop() {
	p.damaged = true
	p.current().Complete = false
}

// apply reports false for a line that does not fit the lines before it.
func (p *processParser) apply(line processLine) bool {
	switch line.Type {
	case runnerLine:
		p.begin(recordedRunner(line))
		return true
	case startingLine:
		return p.starting(line)
	case incompleteLine:
		p.current().Complete = false
		return true
	case closedLine:
		p.current().Closed = true
		return true
	case resolvedLine, startedLine, endedLine:
		return p.observe(line)
	}
	return false
}

func recordedRunner(line processLine) *ProcessRunner {
	runner := &ProcessRunner{Version: line.Version, PID: line.PID, StartTime: line.StartTime}
	if line.BootID != "" {
		runner.Host = &proctree.Host{BootID: line.BootID, PIDNamespace: line.PIDNamespace}
	}
	return runner
}

func (p *processParser) begin(runner *ProcessRunner) {
	p.damaged = false
	complete := runner != nil && runner.Version == ProcessRecordVersion
	p.segments = append(p.segments, ProcessSegment{Runner: runner, Complete: complete})
}

// current is the segment of the last runner line, or of a missing one.
func (p *processParser) current() *ProcessSegment {
	if len(p.segments) == 0 {
		p.begin(nil)
	}
	return &p.segments[len(p.segments)-1]
}

func (p *processParser) starting(line processLine) bool {
	if line.Entry <= p.last {
		return false
	}
	p.last = line.Entry
	if p.damaged || p.current().Closed {
		p.begin(nil)
	}
	segment := p.current()
	p.entries[line.Entry] = entryPlace{segment: len(p.segments) - 1, index: len(segment.Entries)}
	segment.Entries = append(segment.Entries, ProcessEntry{Number: line.Entry, Kind: line.Kind, NodeID: line.NodeID})
	return true
}

// observe adds a line to the entry it names. A resolved line is written by a
// later command, so its entry may be in any segment; the others belong to the
// runner that is still recording.
func (p *processParser) observe(line processLine) bool {
	place, found := p.entries[line.Entry]
	if !found {
		return false
	}
	segment := &p.segments[place.segment]
	entry := &segment.Entries[place.index]
	if line.Type == resolvedLine {
		entry.Resolved = line.Outcome
		return true
	}
	if place.segment != len(p.segments)-1 || segment.Closed || entry.Ended {
		return false
	}
	if line.Type == endedLine {
		entry.Ended = true
		return true
	}
	if entry.Identity != nil {
		return false
	}
	entry.Identity = &proctree.Identity{PID: line.PID, Start: *line.StartTime}
	return true
}
