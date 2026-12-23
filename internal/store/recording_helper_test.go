package store

import "io"

// recordingWriter is a new writer with the owned-process record switched on.
func recordingWriter(s Store, graph []byte, warnings io.Writer) *Writer {
	w := s.NewWriter(graph)
	w.RecordProcesses(warnings)
	return w
}
