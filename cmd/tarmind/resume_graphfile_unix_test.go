//go:build linux || darwin

package main

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// The manifest names the graph file and is untrusted: a pipe or a device there
// is refused instead of being read under the run lock.
func TestRunsResumeReadsOnlyARegularGraphFile(t *testing.T) {
	s, id := secretRun(t)
	cutLog(t, s, id, events.NodeStarted, "w")
	fifo := filepath.Join(t.TempDir(), "graph.yaml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, "/dev/zero"} {
		editManifest(t, s, id, func(m map[string]any) { m["graph_path"] = path })
		requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "w"}, exit: exitRun, code: resume.CodeGraphChanged, message: "not a regular file"})
	}
}
