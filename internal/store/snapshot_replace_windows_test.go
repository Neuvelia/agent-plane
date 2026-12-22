//go:build windows

package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// releaseOnDenyFS closes a reader's handle on summary.json after the first
// rename onto it was refused, as a listing that finishes reading would.
type releaseOnDenyFS struct {
	osFS
	reader *os.File
	denied int
}

func (f *releaseOnDenyFS) Rename(oldPath, newPath string) error {
	err := f.osFS.Rename(oldPath, newPath)
	if err != nil && f.reader != nil {
		f.denied++
		_ = f.reader.Close()
		f.reader = nil
	}
	return err
}

func TestASnapshotReaderOnWindowsOnlyDelaysTheReplace(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	finishedRun(t, s, runA, time.Now().UTC())
	rec := readSnapshot(t, s, runA)
	reader, err := os.Open(snapshotPath(s, runA)) // os.Open does not share delete on Windows
	if err != nil {
		t.Fatal(err)
	}
	fs := &releaseOnDenyFS{reader: reader}
	t.Cleanup(func() {
		if fs.reader != nil {
			_ = fs.reader.Close()
		}
	})
	rec.Summary.Status = "failed"
	if err := writeSnapshotFile(fs, filepath.Dir(snapshotPath(s, runA)), rec.Summary, rec.LogBytes); err != nil {
		t.Fatalf("a reader's handle made the snapshot replace fail: %v", err)
	}
	if fs.denied != 1 {
		t.Fatalf("the open reader did not refuse the first rename (denied %d times)", fs.denied)
	}
	if got := readSnapshot(t, s, runA); got.Status != "failed" {
		t.Fatalf("snapshot not replaced: %+v", got)
	}
}

func TestAReaderThatNeverLetsGoKeepsTheOldSnapshotAndLeavesNoTempFile(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	finishedRun(t, s, runA, time.Now().UTC())
	rec := readSnapshot(t, s, runA)
	reader, err := os.Open(snapshotPath(s, runA))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	dir := filepath.Dir(snapshotPath(s, runA))
	oldStatus := rec.Status
	rec.Summary.Status = "failed"
	err = writeSnapshotFile(osFS{}, dir, rec.Summary, rec.LogBytes)
	var werr *SnapshotWriteError
	if !errors.As(err, &werr) {
		t.Fatalf("want a *SnapshotWriteError after the attempts ran out, got %v", err)
	}
	if got := readSnapshot(t, s, runA); got.Status != oldStatus {
		t.Fatalf("the old snapshot was not kept: %+v", got)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}
