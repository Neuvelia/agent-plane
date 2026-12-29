//go:build !windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The owned-process record is machine-local data (ADR-0083 decision 6): an
// export is the same with and without it.
func TestRunsExportLeavesOutTheProcessRecord(t *testing.T) {
	storeDir := t.TempDir()
	stored := readStoredFixture(t)
	var warnings bytes.Buffer
	writer := recordingWriter(store.Store{Dir: storeDir}, []byte(fixtureGraph), &warnings)
	for _, event := range stored {
		if err := writer.Append(event); err != nil {
			t.Fatal(err)
		}
	}
	writer.Processes().Recorder(store.ProcessShell, "only-in-the-record").Starting().Started(proctree.Identity{PID: 7654321, Start: 1234567})
	if err := writer.Close(); err != nil || warnings.Len() != 0 {
		t.Fatalf("%v %q", err, warnings.String())
	}
	id := string(stored[0].RunID)
	record := filepath.Join(storeDir, id, "processes.jsonl")
	if data, err := os.ReadFile(record); err != nil || !strings.Contains(string(data), "7654321") {
		t.Fatalf("the run has no record to leave out: %q %v", data, err)
	}
	export := func(format string) string {
		code, out, errout := cli(t, "runs", "export", id, "--format", format, "--store-dir", storeDir)
		if code != exitOK || out == "" {
			t.Fatalf("code=%d stderr=%s", code, errout)
		}
		return out + errout
	}
	with := map[string]string{"json": export("json"), "csv": export("csv")}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	for format, text := range with {
		if text != export(format) || strings.Contains(text, "only-in-the-record") || strings.Contains(text, "7654321") || strings.Contains(text, "boot_id") {
			t.Errorf("the %s export depends on the process record:\n%s", format, text)
		}
	}
}

// readStoredFixture is the finished run of the current schema fixture.
func readStoredFixture(t *testing.T) []events.Event {
	t.Helper()
	storeDir := t.TempDir()
	dir := filepath.Join(storeDir, fixtureRunID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join("..", "..", "internal", "store", "testdata", "schemas", "v18.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"events.jsonl": log, "graph.yaml": []byte(fixtureGraph)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run, err := store.Store{Dir: storeDir}.Read(fixtureRunID)
	if err != nil {
		t.Fatal(err)
	}
	return run.Events
}
