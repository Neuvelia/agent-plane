package store

import (
	"errors"
	"path/filepath"
	"strings"

	"agentplane/internal/domain/events"
)

// ArtifactEntry is one artifact an event log announced, with what a check of the
// file found now (F3.5 requirement 9). The producer fields come from the event
// envelope. It carries no filesystem path: the file location is derived by
// ArtifactLocation for the CLI only, never for an API body.
type ArtifactEntry struct {
	ArtifactID        string              `json:"artifact_id,omitempty"`
	Type              events.ArtifactType `json:"type"`
	MediaType         string              `json:"media_type"`
	SizeBytes         int64               `json:"size_bytes"`
	SHA256            string              `json:"sha256,omitempty"`
	Stream            events.Stream       `json:"stream,omitempty"`
	Truncated         bool                `json:"truncated"`
	OmittedBytes      int64               `json:"omitted_bytes"`
	RedactionsApplied bool                `json:"redactions_applied"`
	Failure           string              `json:"failure,omitempty"`
	NodeID            string              `json:"node_id"`
	NodeRunID         string              `json:"node_run_id"`
	AttemptID         string              `json:"attempt_id"`
	State             ArtifactState       `json:"state"`
}

// ListArtifacts returns the artifacts named by the artifact_recorded events, in
// event order. The state is checked against the file without hashing it (size
// only; OpenArtifact proves the hash). A record that has no file (a write
// failure or no room) is missing, and so is a file that is a symlink or cannot be
// inspected: a listing never fails the run it belongs to.
func (s Store) ListArtifacts(runID string, log []events.Event) []ArtifactEntry {
	var entries []ArtifactEntry
	for _, event := range log {
		p, ok := event.Payload.(events.ArtifactRecordedPayload)
		if !ok {
			continue
		}
		entries = append(entries, ArtifactEntry{
			ArtifactID: p.ArtifactID, Type: p.Type, MediaType: p.MediaType, SizeBytes: p.SizeBytes,
			SHA256: p.SHA256, Stream: p.Stream, Truncated: p.Truncated, OmittedBytes: p.OmittedBytes,
			RedactionsApplied: p.RedactionsApplied, Failure: p.Failure,
			NodeID: event.NodeID, NodeRunID: string(event.NodeRunID), AttemptID: string(event.AttemptID),
			State: s.artifactState(runID, p),
		})
	}
	return entries
}

func (s Store) artifactState(runID string, p events.ArtifactRecordedPayload) ArtifactState {
	if p.ArtifactID == "" || p.Failure != "" || p.SizeBytes == 0 {
		return ArtifactMissing
	}
	state, err := s.ArtifactStateOf(runID, p.ArtifactID, p.SizeBytes)
	if err != nil || state == "" {
		// ErrArtifactUnsafe and I/O errors read as "not there", never as a path.
		return ArtifactMissing
	}
	return state
}

// ErrArtifactNotRecorded means no artifact_recorded event of the run names the
// artifact with a stored file.
var ErrArtifactNotRecorded = errors.New("artifact is not recorded by this run")

// RecordedArtifactSize returns the size an artifact_recorded event of the log
// gives for artifactID, so the content route trusts the trace and never the
// client. It returns ErrArtifactNotRecorded for an id no event names.
func RecordedArtifactSize(log []events.Event, artifactID string) (int64, error) {
	for _, event := range log {
		p, ok := event.Payload.(events.ArtifactRecordedPayload)
		if ok && p.ArtifactID == artifactID && p.Failure == "" && p.SizeBytes > 0 {
			return p.SizeBytes, nil
		}
	}
	return 0, ErrArtifactNotRecorded
}

// ArtifactLocation is the file a stored artifact lives in, for the CLI to show.
// It is meaningful only for an id that passed ValidArtifactID.
func (s Store) ArtifactLocation(runID, artifactID string) string {
	return filepath.Join(s.Dir, runID, artifactsDir, strings.TrimPrefix(artifactID, artifactIDPrefix))
}
