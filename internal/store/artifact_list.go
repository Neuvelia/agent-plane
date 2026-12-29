package store

import "github.com/Neuvelia/tarmind/internal/domain/events"

// RunArtifact is one artifact_recorded fact of a run together with the state of
// its file (F3.5 requirement 9). It carries metadata only, never content and
// never a filesystem path, so the loopback API can serve it as is.
type RunArtifact struct {
	// ArtifactID and SHA256 are empty for a record with no file (size 0).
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
	// NodeID, NodeRunID and AttemptID name the producer (the event envelope).
	NodeID    string           `json:"node_id"`
	NodeRunID events.NodeRunID `json:"node_run_id"`
	AttemptID events.AttemptID `json:"attempt_id"`
	// Sequence is the sequence of the announcing event.
	Sequence uint64        `json:"sequence"`
	State    ArtifactState `json:"state"`
}

// RunArtifacts lists the artifacts that evs announce, in event order, each with
// the cheap listing state of its file (ArtifactStateOf: presence and size, no
// hash). A record without a file (size 0, a write failure) is missing. A file
// that cannot be checked safely (a symlink, an unreadable directory) is also
// missing: there is nothing the content route would serve. A run with no
// artifact_recorded event gives an empty, non-nil list.
func (s Store) RunArtifacts(runID string, evs []events.Event) []RunArtifact {
	list := []RunArtifact{}
	for _, e := range evs {
		p, ok := e.Payload.(events.ArtifactRecordedPayload)
		if e.Type != events.ArtifactRecorded || !ok {
			continue
		}
		entry := runArtifact(e, p)
		entry.State = s.listingState(runID, p)
		list = append(list, entry)
	}
	return list
}

// listingState classifies the file of one record; see RunArtifacts.
func (s Store) listingState(runID string, p events.ArtifactRecordedPayload) ArtifactState {
	if p.ArtifactID == "" || p.SizeBytes == 0 {
		return ArtifactMissing
	}
	state, err := s.ArtifactStateOf(runID, p.ArtifactID, p.SizeBytes)
	if err != nil {
		return ArtifactMissing
	}
	return state
}

func runArtifact(e events.Event, p events.ArtifactRecordedPayload) RunArtifact {
	return RunArtifact{
		ArtifactID: p.ArtifactID, Type: p.Type, MediaType: p.MediaType, SizeBytes: p.SizeBytes,
		SHA256: p.SHA256, Stream: p.Stream, Truncated: p.Truncated, OmittedBytes: p.OmittedBytes,
		RedactionsApplied: p.RedactionsApplied, Failure: p.Failure,
		NodeID: e.NodeID, NodeRunID: e.NodeRunID, AttemptID: e.AttemptID, Sequence: e.Sequence,
	}
}

// RecordedArtifact returns the first artifact_recorded record in evs that names
// artifactID with a stored file. Every record of one id names the same bytes
// (the id is their hash), so the first is as good as any. ok is false when no
// event of the run names the id: a reader must then act as if it did not exist.
func RecordedArtifact(evs []events.Event, artifactID string) (events.ArtifactRecordedPayload, bool) {
	for _, e := range evs {
		p, ok := e.Payload.(events.ArtifactRecordedPayload)
		if ok && e.Type == events.ArtifactRecorded && p.ArtifactID == artifactID && p.SizeBytes > 0 {
			return p, true
		}
	}
	return events.ArtifactRecordedPayload{}, false
}

// ArtifactLocation returns the file path of an artifact,
// <store>/<run_id>/artifacts/<hex>, for local CLI users (F3.5 D5). It
// validates both ids. The loopback API never sends this path.
func (s Store) ArtifactLocation(runID, artifactID string) (string, error) {
	return s.artifactPath(runID, artifactID)
}
