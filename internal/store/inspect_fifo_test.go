//go:build linux || darwin

package store

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO with no writer would block whoever opens it.
func TestInspectNeverBlocksOnAFIFO(t *testing.T) {
	for _, name := range []string{eventsFile, snapshotFile, graphFile, lockFile, formatFile} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(inspectRunDir(t, dir, 1, inspectFinished(1)), name)
			if name == formatFile {
				path = filepath.Join(dir, name)
			}
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Skip(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := Store{Dir: dir}.Inspect(context.Background(), 1)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("Inspect blocked on a FIFO")
			}
		})
	}
}
