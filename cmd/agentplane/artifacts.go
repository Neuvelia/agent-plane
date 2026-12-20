package main

import (
	"fmt"
	"io"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
)

// cliArtifact is one stored artifact as `runs show` reports it: the metadata of
// its artifact_recorded event, what a check of the file found now and, for an
// artifact that has a file, where that file lives (F3.5 requirement 8; there is
// no command that prints its content in v1).
type cliArtifact struct {
	store.ArtifactEntry
	Location string `json:"location,omitempty"`
}

func artifactsOf(runStore store.Store, runID string, log []events.Event) []cliArtifact {
	var out []cliArtifact
	for _, entry := range runStore.ListArtifacts(runID, log) {
		artifact := cliArtifact{ArtifactEntry: entry}
		if entry.ArtifactID != "" {
			artifact.Location = runStore.ArtifactLocation(runID, entry.ArtifactID)
		}
		out = append(out, artifact)
	}
	return out
}

// renderArtifacts prints one line per artifact after the events; a run without
// artifacts prints nothing, so the output of an earlier run is unchanged.
func renderArtifacts(w io.Writer, artifacts []cliArtifact) error {
	for _, a := range artifacts {
		line := fmt.Sprintf("artifact %s %s %d bytes %s node=%s attempt=%s", a.Type, a.Stream, a.SizeBytes, a.State, a.NodeID, a.AttemptID)
		if a.Location != "" {
			line += " file=" + a.Location
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}
