package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInspectLeavesOutARunRemovedWhileItIsRead(t *testing.T) {
	dir := t.TempDir()
	inspectRunDir(t, dir, 1, inspectFinished(1))
	inspectRunDir(t, dir, 2, "broken\n")
	gone := filepath.Join(dir, inspectID(1))
	s := Store{Dir: dir, parsed: func(id string) {
		if id == inspectID(1) {
			if err := os.RemoveAll(gone); err != nil {
				t.Error(err)
			}
		}
	}}
	got, err := s.Inspect(context.Background(), 5)
	if err != nil || fmt.Sprint(got.StatusCounts) != "map[corrupt:1]" || len(got.Recent) != 1 {
		t.Fatalf("inspection %+v (%v)", got, err)
	}
}

func TestInspectForgetsARunCaughtHalfDeleted(t *testing.T) {
	dir := t.TempDir()
	run := inspectRunDir(t, dir, 1, inspectFinished(1))
	s := Store{Dir: dir}
	s.parsed = func(string) {
		if err := os.Remove(filepath.Join(run, eventsFile)); err != nil {
			t.Error(err)
		}
	}
	s.inspectedAll = func() {
		if err := os.RemoveAll(run); err != nil {
			t.Error(err)
		}
	}
	got, err := s.Inspect(context.Background(), 5)
	if err != nil || len(got.StatusCounts) != 0 || len(got.Recent) != 0 {
		t.Fatalf("inspection %+v (%v)", got, err)
	}
}

func TestInspectClipsStoredStrings(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("a", 1<<20)
	log := inspectStarted(1) + inspectLine(inspectID(1), 2, "run_finished",
		fmt.Sprintf(`{"status":%q,"duration_ms":1,"node_counts":{},"failure_kind":%q}`, long, long))
	inspectRunDir(t, dir, 1, strings.ReplaceAll(log, `"graph_version":"v"`, `"graph_version":"`+long+`"`))
	got := inspect(t, dir, 1).Recent[0]
	for _, value := range []string{got.Status, got.GraphVersion, got.Finished.FailureKind} {
		if len(value) != maxFieldBytes {
			t.Errorf("kept %d bytes", len(value))
		}
	}
}

// countingReader is a log of size zero bytes that records what was asked.
type countingReader struct{ read, largest int }

func (r *countingReader) ReadAt(p []byte, _ int64) (int, error) {
	clear(p)
	r.read += len(p)
	r.largest = max(r.largest, len(p))
	return len(p), nil
}

func TestBoundedLogGivesUpOnAnEndlessTornLine(t *testing.T) {
	var log countingReader
	_, err := boundedLog(context.Background(), &log, 1<<30, maxLineBytes)
	if !errors.Is(err, errLineTooLong) || log.read > 3*maxLineBytes || log.largest > maxLineBytes {
		t.Fatalf("err %v, read %d, largest %d", err, log.read, log.largest)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	log = countingReader{}
	if _, err := boundedLog(cancelled, &log, 1<<30, maxLineBytes); !errors.Is(err, context.Canceled) || log.read != 0 {
		t.Fatalf("err %v, read %d", err, log.read)
	}
}

func TestInspectCallsASparseTailCorrupt(t *testing.T) {
	dir := t.TempDir()
	run := inspectRunDir(t, dir, 1, inspectStarted(1))
	if err := os.Truncate(filepath.Join(run, eventsFile), 1<<30); err != nil {
		t.Skip(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := inspect(t, dir, 1)
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; got.StatusCounts[StatusCorrupt] != 1 || allocated > 16*maxLineBytes {
		t.Fatalf("inspection %+v allocated %d bytes", got, allocated)
	}
}
