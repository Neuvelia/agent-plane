//go:build !windows

package main

import (
	"io"

	"agentplane/internal/store"
)

// recordingWriter is a new writer with the owned-process record switched on.
func recordingWriter(s store.Store, graph []byte, warnings io.Writer) *store.Writer {
	w := s.NewWriter(graph)
	w.RecordProcesses(warnings)
	return w
}
