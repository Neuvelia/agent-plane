package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func inspectID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func inspectLine(id string, seq int, typ, payload string) string {
	return fmt.Sprintf(`{"event_schema_version":%d,"type":%q,"timestamp":"2026-12-01T09:%02d:%02dZ","sequence":%d,"run_id":%q,"graph_id":"g","graph_version":"v","payload":%s}`+"\n",
		events.SchemaVersion, typ, seq/60, seq%60, seq, id, payload)
}

func inspectRunDir(t *testing.T, dir string, n int, log string) string {
	t.Helper()
	runDir := filepath.Join(dir, inspectID(n))
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{graphFile: "g", eventsFile: log} {
		if err := os.WriteFile(filepath.Join(runDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return runDir
}

func inspectStarted(n int) string {
	return inspectLine(inspectID(n), 1, "run_started", `{"node_count":1}`)
}

func inspectFinished(n int) string {
	return inspectStarted(n) + inspectLine(inspectID(n), 2, "run_finished", `{"status":"failed","duration_ms":7,"node_counts":{},"failure_kind":"executor"}`)
}

func inspect(t *testing.T, dir string, recent int) Inspection {
	t.Helper()
	got, err := Store{Dir: dir}.Inspect(context.Background(), recent)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestInspectCountsEveryState(t *testing.T) {
	dir := t.TempDir()
	inspectRunDir(t, dir, 1, inspectFinished(1))
	inspectRunDir(t, dir, 2, inspectStarted(2))
	running := inspectRunDir(t, dir, 3, inspectStarted(3))
	lock, err := acquireRunLock(filepath.Join(running, lockFile), false)
	if errors.Is(err, ErrLockUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.release() }()
	inspectRunDir(t, dir, 4, "broken\n")
	inspectRunDir(t, dir, 5, strings.Replace(inspectStarted(5), fmt.Sprintf(`"event_schema_version":%d`, events.SchemaVersion), `"event_schema_version":999`, 1))

	got := inspect(t, dir, 2)
	want := "map[corrupt:1 failed:1 interrupted:1 running:1 unsupported:1]"
	if fmt.Sprint(got.StatusCounts) != want || got.MaxSchema != 999 || got.MinSchema != events.SchemaVersion || got.TotalBytes == 0 {
		t.Fatalf("inspection %+v", got)
	}
	// The newest two by start time, ties broken by run ID.
	if len(got.Recent) != 2 || got.Recent[0].RunID != inspectID(1) || got.Recent[1].RunID != inspectID(2) {
		t.Fatalf("recent %+v", got.Recent)
	}
	if f := got.Recent[0].Finished; f == nil || *f != (FinishedFacts{DurationMS: 7, FailureKind: "executor"}) {
		t.Fatalf("finished %+v", got.Recent[0])
	}
	if _, err := os.Stat(filepath.Join(dir, inspectID(1), snapshotFile)); !os.IsNotExist(err) {
		t.Fatalf("Inspect wrote a snapshot: %v", err)
	}
}

func TestInspectReadsThePayloadOfARunListedFromItsSnapshot(t *testing.T) {
	dir := t.TempDir()
	inspectRunDir(t, dir, 1, inspectFinished(1))
	if _, err := (Store{Dir: dir}).List(); err != nil {
		t.Fatal(err)
	}
	if _, ok := (Store{Dir: dir}).trustedSnapshot(inspectID(1)); !ok {
		t.Fatal("no snapshot")
	}
	if got := inspect(t, dir, 1).Recent[0]; got.Finished == nil || got.Finished.DurationMS != 7 {
		t.Fatalf("run %+v", got)
	}
}

func TestInspectDoesNotFollowLinksInsideTheStore(t *testing.T) {
	outside := t.TempDir()
	inspectRunDir(t, outside, 1, inspectFinished(1))
	dir := t.TempDir()
	link := func(target, name string) {
		if err := os.Symlink(target, name); err != nil {
			t.Skip(err)
		}
	}
	// A linked run directory is not a run.
	link(filepath.Join(outside, inspectID(1)), filepath.Join(dir, inspectID(1)))
	// A linked log is not read.
	run := inspectRunDir(t, dir, 2, "")
	if err := os.Remove(filepath.Join(run, eventsFile)); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(outside, inspectID(1), eventsFile), filepath.Join(run, eventsFile))
	link(filepath.Join(outside, inspectID(1), eventsFile), filepath.Join(dir, formatFile))

	got := inspect(t, dir, 5)
	if fmt.Sprint(got.StatusCounts) != "map[corrupt:1]" || got.Format != nil {
		t.Fatalf("inspection %+v", got)
	}
	// Only the graph copy of run 2 is a file of this store.
	if got.TotalBytes != 1 {
		t.Fatalf("total bytes %d", got.TotalBytes)
	}
}

func TestInspectRefusesALineWithoutEnd(t *testing.T) {
	dir := t.TempDir()
	inspectRunDir(t, dir, 1, inspectStarted(1)+strings.Repeat("x", maxLineBytes+1))
	if got := inspect(t, dir, 1); got.StatusCounts[StatusCorrupt] != 1 {
		t.Fatalf("inspection %+v", got)
	}
}

func TestInspectStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	inspectRunDir(t, dir, 1, inspectFinished(1))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Store{Dir: dir}).Inspect(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestInspectReportsFormatAndAbsence(t *testing.T) {
	if got := inspect(t, filepath.Join(t.TempDir(), "absent"), 1); got.Present {
		t.Fatalf("absent store %+v", got)
	}
	dir := t.TempDir()
	for content, want := range map[string]string{"": "0", `{"store_format":9}`: "9", "{": "nil", `{"store_format":-1}`: "nil"} {
		path := filepath.Join(dir, formatFile)
		if content != "" {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := "nil"
		if f := inspect(t, dir, 1).Format; f != nil {
			got = fmt.Sprint(*f)
		}
		if got != want {
			t.Errorf("store.json %q: format %s, want %s", content, got, want)
		}
		_ = os.Remove(path)
	}
}
