package store

import (
	"io"
	"testing"
)

// roadmap: F3.5-AC1
func TestArtifactKeepsOnlyAPrefixWhenDeduplicationReleasesRoom(t *testing.T) {
	for limit, prefix := range map[int64]string{8: "", 10: "st"} {
		history, artifacts, run := newArtifacts(t, 0, limit)
		result, err := truncateBesideDuplicate(t, artifacts)
		if err != nil || result.Size != int64(len(prefix)) || !result.Truncated || result.Omitted != int64(len("startend")-len(prefix)) {
			t.Fatalf("limit %d: result = %+v, %v", limit, result, err)
		}
		if prefix == "" {
			if result.Stored || result.ID != "" {
				t.Fatalf("no room for a prefix: %+v", result)
			}
			continue
		}
		file, state, err := (Store{Dir: history.Dir}).OpenArtifact(run, result.ID, int64(len(prefix)))
		if err != nil || state != ArtifactAvailable {
			t.Fatalf("reopen: %s, %v", state, err)
		}
		content, err := io.ReadAll(file)
		if closeErr := file.Close(); err != nil || closeErr != nil || string(content) != prefix {
			t.Fatalf("read %q, want %q: %v, %v", content, prefix, err, closeErr)
		}
	}
}

func truncateBesideDuplicate(t *testing.T, artifacts *Artifacts) (ArtifactResult, error) {
	t.Helper()
	original := store1(t, artifacts, "same")
	duplicate := artifacts.Begin()
	writeChunk(t, duplicate, "same")
	// The duplicate reserves the same four bytes until it is sealed.
	stream := artifacts.Begin()
	writeChunk(t, stream, "start")
	if result, err := duplicate.Finish(); err != nil || result.ID != original.ID {
		t.Fatalf("duplicate = %+v, %v", result, err)
	}
	writeChunk(t, stream, "end")
	return stream.Finish()
}

func writeChunk(t *testing.T, stream *ArtifactStream, text string) {
	t.Helper()
	if written, err := stream.Write([]byte(text)); err != nil || written != len(text) {
		t.Fatalf("write %q: %d, %v", text, written, err)
	}
}
