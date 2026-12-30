package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// roadmap: F3.2-AC2
func TestListRebuildsALinkedSnapshotFromTheLog(t *testing.T) {
	history := Store{Dir: t.TempDir()}
	finishedRun(t, history, runA, time.Now().UTC())
	rewriteSnapshot(t, history, runA, func(record *snapshotRecord) { record.Status = "failed" })
	path := snapshotPath(history, runA)
	target := filepath.Join(history.Dir, "external.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := history.List()
	if err != nil || len(listed) != 1 || listed[0].Status != "succeeded" {
		t.Fatalf("want the status from events, got %+v, %v", listed, err)
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("expected a rebuilt snapshot: %v, %v", info, err)
	}
	if after, err := os.ReadFile(target); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("link target changed or unreadable: %v", err)
	}
}
