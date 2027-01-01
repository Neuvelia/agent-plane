package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// cliArtifact is one artifact in `runs show` (F3.5 T4): the metadata and state
// the loopback API lists, plus the file location for local CLI users (D5). The
// store type is embedded so its JSON fields stay flat beside location, exactly
// as GET /runs/{id} names them.
type cliArtifact struct {
	store.RunArtifact
	// Location is <store>/<run_id>/artifacts/<hex>; empty when no file was
	// stored (a size-0 record).
	Location string `json:"location,omitempty"`
}

// listArtifacts lists the artifacts a stored run announces, with their state and
// file location. A run without artifact_recorded events gives an empty list.
func listArtifacts(runStore store.Store, runID string, evs []events.Event) []cliArtifact {
	listed := runStore.RunArtifacts(runID, evs)
	out := make([]cliArtifact, 0, len(listed))
	for _, a := range listed {
		entry := cliArtifact{RunArtifact: a}
		if a.ArtifactID != "" {
			entry.Location, _ = runStore.ArtifactLocation(runID, a.ArtifactID) // an invalid id has no location
		}
		out = append(out, entry)
	}
	return out
}

// renderArtifacts prints one line per artifact after the event replay; nothing
// for a run without artifacts.
func renderArtifacts(w io.Writer, artifacts []cliArtifact) error {
	if len(artifacts) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(w, "Artifacts:"); err != nil {
		return err
	}
	for _, a := range artifacts {
		if _, err := fmt.Fprintln(w, artifactLine(a)); err != nil {
			return err
		}
	}
	return nil
}

// artifactLine renders "id node attempt type/stream size state [notes]
// location". The id comes first so that it can be copied into `runs artifact`;
// a record without a file has "-".
func artifactLine(a cliArtifact) string {
	kind := string(a.Type)
	if a.Stream != "" {
		kind += "/" + string(a.Stream)
	}
	id := a.ArtifactID
	if id == "" {
		id = "-"
	}
	parts := []string{id, a.NodeID, string(a.AttemptID), kind, fmt.Sprintf("%d bytes", a.SizeBytes), string(a.State)}
	if a.Truncated {
		parts = append(parts, fmt.Sprintf("truncated (%d bytes omitted)", a.OmittedBytes))
	}
	if a.Failure != "" {
		parts = append(parts, "failure "+a.Failure)
	}
	if a.RedactionsApplied {
		parts = append(parts, "redacted")
	}
	if a.Location != "" {
		parts = append(parts, a.Location)
	}
	return "  " + strings.Join(parts, "  ")
}
