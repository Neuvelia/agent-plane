package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func announced(seq uint64, p events.ArtifactRecordedPayload) events.Event {
	return events.Event{Type: events.ArtifactRecorded, Sequence: seq, NodeID: "n", NodeRunID: "nr", AttemptID: "at", Payload: p}
}

func storedLog(res ArtifactResult) events.ArtifactRecordedPayload {
	return events.ArtifactRecordedPayload{ArtifactID: res.ID, Type: events.ArtifactLog, MediaType: "text/plain", SizeBytes: res.Size, SHA256: res.SHA256, Stream: events.Stdout}
}

// The listing follows event order, keeps the producer, and reports a record
// without a file and a symlinked file as missing (the content route's 404).
func TestRunArtifactsListsEveryRecordWithItsState(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	kept, linked := store1(t, a, "kept"), store1(t, a, "linked")
	failed := events.ArtifactRecordedPayload{Type: events.ArtifactLog, MediaType: "text/plain", Stream: events.Stderr, Truncated: true, OmittedBytes: 3, Failure: events.ArtifactFailureWriteFailed}
	path := filepath.Join(artifactDir(s, run), linked.SHA256)
	target := filepath.Join(t.TempDir(), "copy")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	symlinked := os.Symlink(target, path) == nil
	evs := []events.Event{{Type: events.RunStarted, Sequence: 1}, announced(2, storedLog(kept)), announced(3, failed), announced(4, storedLog(linked))}
	got := s.RunArtifacts(run, evs)
	if len(got) != 3 || got[0].ArtifactID != kept.ID || got[0].State != ArtifactAvailable || got[0].Sequence != 2 || got[0].AttemptID != "at" {
		t.Fatalf("listing: %+v", got)
	}
	if got[1].State != ArtifactMissing || got[1].Failure != events.ArtifactFailureWriteFailed {
		t.Fatalf("failed record: %+v", got[1])
	}
	if symlinked && got[2].State != ArtifactMissing {
		t.Fatalf("symlinked file: %+v", got[2])
	}
	if empty := s.RunArtifacts(run, evs[:1]); empty == nil || len(empty) != 0 {
		t.Fatalf("no records: %#v", empty)
	}
}

// Only a record with a stored file can be looked up by id.
func TestRecordedArtifactFindsOnlyAnnouncedStoredIDs(t *testing.T) {
	_, a, _ := newArtifacts(t, 0, 0)
	res := store1(t, a, "content")
	evs := []events.Event{announced(1, events.ArtifactRecordedPayload{Type: events.ArtifactLog, MediaType: "text/plain", Stream: events.Stdout}), announced(2, storedLog(res))}
	if p, ok := RecordedArtifact(evs, res.ID); !ok || p.SizeBytes != res.Size {
		t.Fatalf("stored id: %+v %v", p, ok)
	}
	if _, ok := RecordedArtifact(evs, ArtifactID(res.SHA256[:63]+"0")); ok {
		t.Fatal("an id no event names was found")
	}
	if _, ok := RecordedArtifact(evs, ""); ok {
		t.Fatal("the empty id of a size-0 record was found")
	}
}
