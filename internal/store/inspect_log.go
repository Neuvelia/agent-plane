package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// maxLineBytes bounds one log line Inspect reads. Recorded values, diffs and
// log chunks are bounded far below it; a longer line makes the run corrupt.
const maxLineBytes = 16 << 20

var errNotRegular = errors.New("not a regular file")

// openRegular opens path for reading only if it names a regular file itself:
// a link, a FIFO or a device is refused without being opened.
func openRegular(path string) (*os.File, error) {
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, notRegular(path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|openPlainFile, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && !os.SameFile(named, opened) {
		err = notRegular(path)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func notRegular(path string) error {
	return fmt.Errorf("open %s: %w", filepath.Base(path), errNotRegular)
}

// readPlain reads a whole regular file of at most limit bytes.
func readPlain(path string, limit int64) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), limit)
	}
	return data, nil
}

// plainSnapshot is trustedSnapshot without following a link.
func (s Store) plainSnapshot(runID string) (Summary, bool) {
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

// logScan is one streamed pass over a log; it retains no event.
type logScan struct {
	summary  Summary
	finished *FinishedFacts
}

// scanPlain reads a run's log as Read does, one line at a time.
func (s Store) scanPlain(ctx context.Context, runID string) (logScan, error) {
	dir := filepath.Join(s.Dir, runID)
	log, openErr := openRegular(filepath.Join(dir, eventsFile))
	live, err := runIsLive(dir)
	if err != nil {
		return logScan{}, closeAfter(log, err)
	}
	// Read requires the graph snapshot, so a run without one is not readable.
	if graph, err := os.Lstat(filepath.Join(dir, graphFile)); openErr == nil && (err != nil || !graph.Mode().IsRegular()) {
		openErr = errors.Join(errNotRegular, err)
	}
	if openErr != nil {
		if live {
			return logScan{}, closeAfter(log, ErrRunStarting)
		}
		return logScan{}, closeAfter(log, openErr)
	}
	scan, err := scanStream(ctx, runFiles{dir: dir, log: log, live: live, readable: func(r io.ReaderAt, size int64) (io.Reader, error) {
		return boundedLog(ctx, r, size, maxLineBytes)
	}}, runID)
	return scan, closeAfter(log, err)
}

func scanStream(ctx context.Context, files runFiles, runID string) (logScan, error) {
	log, live, err := files.snapshotLog()
	if err != nil {
		return logScan{}, err
	}
	rec := Record{Summary: Summary{RunID: runID, Status: StatusInterrupted}}
	finished, err := scanLines(ctx, &rec, bufio.NewReader(log))
	var unsupported *UnsupportedSchemaError
	switch {
	case errors.As(err, &unsupported):
		return logScan{summary: header(files.log, runID)}, err
	case err != nil:
		return logScan{}, err
	case rec.Summary.LastSequence == 0 && live:
		return logScan{}, ErrRunStarting
	case rec.Summary.LastSequence == 0:
		return logScan{}, fmt.Errorf("corrupt event log %s: no readable events", runID)
	case finished == nil && live:
		rec.Summary.Status = StatusRunning
	}
	return logScan{summary: rec.Summary, finished: finished}, nil
}

// scanLines folds every complete line into rec and returns what the
// run_finished event said, or nil without one.
func scanLines(ctx context.Context, rec *Record, reader *bufio.Reader) (finished *FinishedFacts, err error) {
	for ctx.Err() == nil {
		line, complete, err := readLine(reader)
		if err != nil || !complete {
			return finished, err
		}
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		e, err := decodeNextEvent(rec, line, finished != nil)
		if err != nil {
			return finished, err
		}
		if p, ok := e.Payload.(events.RunFinishedPayload); ok {
			finished = &FinishedFacts{DurationMS: p.DurationMS, FailureKind: clip(p.FailureKind), Reason: clip(p.Reason)}
		}
		rec.Summary.observeRun(e)
	}
	return nil, ctx.Err()
}

// readLine returns the next newline-terminated line; complete is false at the
// end of the log, where a line without a newline is not an event.
func readLine(reader *bufio.Reader) (line []byte, complete bool, err error) {
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > maxLineBytes {
			return nil, false, errLineTooLong
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, true, nil
		case errors.Is(err, io.EOF):
			return nil, false, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, false, fmt.Errorf("read event log: %w", err)
		}
	}
}

// header is what an unsupported run still shows: the identifying fields of its
// first line.
func header(log io.ReaderAt, runID string) Summary {
	sum := Summary{RunID: runID}
	line, err := bufio.NewReader(io.NewSectionReader(log, 0, 1<<16)).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return sum
	}
	var first struct {
		Version      int       `json:"event_schema_version"`
		GraphVersion string    `json:"graph_version"`
		Timestamp    time.Time `json:"timestamp"`
	}
	if json.Unmarshal(line, &first) == nil {
		sum.MinSchema, sum.GraphVersion, sum.StartedAt = first.Version, first.GraphVersion, first.Timestamp
	}
	return sum
}

// maxFieldBytes bounds a stored string Inspect keeps. It is longer than every
// value of a closed set and than a graph version hash (74 bytes), so a clipped
// value is never a valid one.
const maxFieldBytes = 128

// clip keeps the start of value without holding on to the rest of it.
func clip(value string) string {
	if len(value) <= maxFieldBytes {
		return value
	}
	return strings.Clone(value[:maxFieldBytes])
}
