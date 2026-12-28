//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The Job Object ends the children with the runner, so Windows writes no record.
func TestWindowsComposesNoRecordAndWritesNoFile(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	dir := t.TempDir()
	writer := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	record := recordProcesses(writer, nil)
	t.Cleanup(func() { _ = writer.Close() })
	storeEvent(t, writer, id, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	if record.of(store.ProcessShell, "a") != nil {
		t.Fatal("a recorder on Windows")
	}
	if _, err := os.Lstat(filepath.Join(dir, id, "processes.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("a record was written: %v", err)
	}
}
