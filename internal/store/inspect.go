package store

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Inspect is the read-only listing of F3.11 (ADR-0076 decision 7). Unlike List
// it writes nothing (no summary.json refresh), follows no link inside the
// store, opens only regular files and keeps a bounded part of each log in
// memory. It only reads facts; callers decide which of them may be shown.

const (
	// inspectBatch is how many directory entries are read at a time.
	inspectBatch = 256
	// maxStatusBytes bounds a status kept as a count key; the known ones are
	// shorter.
	maxStatusBytes = 32
)

// Inspection is what Inspect read. Format is nil when store.json cannot be read.
// The other fields after Readable are set only for a readable store.
type Inspection struct {
	Present  bool
	Readable bool
	Format   *int
	// TotalBytes sums the regular files below the store.
	TotalBytes int64
	// StatusCounts counts runs by their stored, unchecked status.
	StatusCounts map[string]int
	// MinSchema and MaxSchema bound the event schemas seen; zero when none was.
	MinSchema, MaxSchema int
	// Recent holds the newest runs, newest first.
	Recent []InspectedRun
}

// InspectedRun is one of the newest runs. Every string is as stored and
// untrusted. Finished is nil for a run without a readable run_finished event.
type InspectedRun struct {
	RunID        string
	Status       string
	GraphVersion string
	StartedAt    time.Time
	FinishedAt   *time.Time
	Finished     *FinishedFacts
}

// FinishedFacts is what Inspect copies from a run_finished payload.
type FinishedFacts struct {
	DurationMS  int64
	FailureKind string
	Reason      string
}

// Inspect reads the store and keeps the newest recent runs. A missing or
// unreadable store is an answer, not an error; only a done ctx is an error.
func (s Store) Inspect(ctx context.Context, recent int) (Inspection, error) {
	info, err := os.Stat(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return Inspection{}, ctx.Err()
	}
	unreadable := Inspection{Present: true}
	if err != nil || !info.IsDir() {
		return unreadable, ctx.Err()
	}
	out := Inspection{Present: true, Readable: true, StatusCounts: map[string]int{}}
	if err := s.inspectRuns(ctx, &out, recent); err != nil {
		if ctx.Err() != nil {
			return Inspection{}, ctx.Err()
		}
		return unreadable, nil
	}
	s.finishRecent(ctx, out.Recent)
	out.Format = s.inspectFormat()
	out.TotalBytes = s.inspectBytes(ctx)
	return out, ctx.Err()
}

func (s Store) inspectRuns(ctx context.Context, out *Inspection, recent int) (err error) {
	dir, err := os.Open(s.Dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	for {
		entries, readErr := dir.ReadDir(inspectBatch)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			// A link to a directory is not a directory here.
			if entry.IsDir() && ValidRunID(entry.Name()) {
				s.inspectRun(ctx, entry.Name(), out, recent)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (s Store) inspectRun(ctx context.Context, runID string, out *Inspection, recent int) {
	run, schemas, listed := s.inspectSummary(ctx, runID)
	if !listed {
		return
	}
	status := run.Status
	if len(status) > maxStatusBytes {
		status = status[:maxStatusBytes]
	}
	out.StatusCounts[strings.Clone(status)]++
	out.addSchemas(schemas.min, schemas.max)
	at, _ := slices.BinarySearchFunc(out.Recent, run, newestFirst)
	out.Recent = slices.Insert(out.Recent, at, run)
	out.Recent = out.Recent[:min(len(out.Recent), recent)]
}

func newestFirst(a, b InspectedRun) int {
	if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
		return c
	}
	return strings.Compare(a.RunID, b.RunID)
}

func (i *Inspection) addSchemas(low, high int) {
	if low > 0 && (i.MinSchema == 0 || low < i.MinSchema) {
		i.MinSchema = low
	}
	i.MaxSchema = max(i.MaxSchema, high)
}

type schemaRange struct{ min, max int }

// inspectSummary reads one run from its trusted snapshot, else from its log.
// listed is false for a run that is still being created.
func (s Store) inspectSummary(ctx context.Context, runID string) (InspectedRun, schemaRange, bool) {
	if summary, ok := s.plainSnapshot(runID); ok {
		return inspected(runID, summary), schemaRange{summary.MinSchema, summary.MaxSchema}, true
	}
	scan, err := s.scanPlain(ctx, runID)
	var unsupported *UnsupportedSchemaError
	switch {
	case err == nil:
		run := inspected(runID, scan.summary)
		run.Finished = scan.finished
		return run, schemaRange{scan.summary.MinSchema, scan.summary.MaxSchema}, true
	case errors.Is(err, ErrRunStarting):
		return InspectedRun{}, schemaRange{}, false
	case errors.As(err, &unsupported):
		run := InspectedRun{RunID: runID, Status: StatusUnsupported, StartedAt: scan.summary.StartedAt, GraphVersion: scan.summary.GraphVersion}
		return run, schemaRange{scan.summary.MinSchema, unsupported.Version}, true
	}
	return InspectedRun{RunID: runID, Status: StatusCorrupt}, schemaRange{}, true
}

func inspected(runID string, summary Summary) InspectedRun {
	return InspectedRun{RunID: runID, Status: summary.Status, GraphVersion: summary.GraphVersion, StartedAt: summary.StartedAt, FinishedAt: summary.FinishedAt}
}

// finishRecent reads the run_finished payload of the newest runs that were
// listed from a snapshot. A log that cannot be read leaves it unknown.
func (s Store) finishRecent(ctx context.Context, runs []InspectedRun) {
	for i := range runs {
		if runs[i].Finished != nil || runs[i].FinishedAt == nil {
			continue
		}
		if scan, err := s.scanPlain(ctx, runs[i].RunID); err == nil {
			runs[i].Finished = scan.finished
		}
	}
}

// inspectFormat is the store_format of store.json, 0 without the file, or nil
// when it cannot be read or parsed.
func (s Store) inspectFormat() *int {
	data, err := readPlain(filepath.Join(s.Dir, formatFile), maxSnapshotBytes)
	if errors.Is(err, os.ErrNotExist) {
		return new(int)
	}
	if err != nil {
		return nil
	}
	f, err := parseFormat(data)
	var newer *FormatError
	if err != nil && !errors.As(err, &newer) {
		return nil
	}
	return &f.StoreFormat
}

// inspectBytes sums the regular files below the store. What cannot be read is
// left out; links are not followed, except the store directory itself.
func (s Store) inspectBytes(ctx context.Context) int64 {
	root, err := filepath.EvalSymlinks(s.Dir)
	if err != nil {
		return 0
	}
	var total int64
	// The walk can only fail through ctx, which the caller checks.
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, walkErr error) error {
		// An unreadable directory is skipped, its readable siblings still count.
		size, err := entryBytes(entry, walkErr)
		if err == nil {
			total += size
		}
		return ctx.Err()
	})
	return total
}
