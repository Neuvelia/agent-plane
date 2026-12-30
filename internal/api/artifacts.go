package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// Artifact content route (F3.5 requirement 8, ADR-0074 decision 8). The client
// names a run and an artifact id; the server resolves the file itself. The id
// must match the strict pattern and be announced by an artifact_recorded event
// of that run. Every refusal is a JSON error that never carries a path.

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	runID, artifactID := r.PathValue("id"), r.PathValue("artifact_id")
	if !store.ValidArtifactID(artifactID) {
		writeUnknownArtifact(w)
		return
	}
	rec, err := s.Store.Read(runID)
	if err != nil {
		writeReadFailure(w, err)
		return
	}
	recorded, ok := store.RecordedArtifact(rec.Events, artifactID)
	if !ok {
		writeUnknownArtifact(w)
		return
	}
	s.serveArtifact(w, r, runID, artifactID, recorded)
}

// serveArtifact opens the file through the store reader, which checks both path
// levels, SameFile and the whole-file hash before any header is written, then
// serves the body (or one requested range) from that same handle.
func (s *Server) serveArtifact(w http.ResponseWriter, r *http.Request, runID, artifactID string, recorded events.ArtifactRecordedPayload) {
	f, state, err := s.Store.OpenArtifact(runID, artifactID, recorded.SizeBytes)
	if err != nil {
		// A symlink or a swapped file reads as absent; any other failure is
		// the store's, reported without the OS message (it holds a path).
		if errors.Is(err, store.ErrArtifactUnsafe) {
			writeUnknownArtifact(w)
			return
		}
		writeError(w, http.StatusInternalServerError, "store", "could not read the artifact")
		return
	}
	switch state {
	case store.ArtifactMissing:
		writeArtifactState(w, http.StatusNotFound, "not_found", "the artifact file is missing", state)
		return
	case store.ArtifactCorrupt:
		writeArtifactState(w, http.StatusConflict, "corrupt", "the artifact file does not match its recorded size or hash", state)
		return
	}
	defer func() { _ = f.Close() }() // read-only handle: a close error changes nothing sent
	h := w.Header()
	h.Set("Content-Type", artifactContentType(recorded.Type))
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	stripMultipleRanges(r)
	// Serve exactly the recorded, hashed length: bytes appended to the file
	// after the hash are never sent, and a file cut short after it ends the
	// body early (short of Content-Length) instead of serving other bytes.
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(f, 0, recorded.SizeBytes))
}

// artifactContentType never follows the recorded media type: a log and test
// output are plain UTF-8 text and anything else is opaque bytes, so no body is
// ever HTML.
func artifactContentType(t events.ArtifactType) string {
	if t == events.ArtifactLog || t == events.ArtifactTestOutput {
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

// stripMultipleRanges drops a multi-range request so the answer is the whole
// body (RFC 9110 lets a server ignore Range) instead of a multipart response
// whose type is not the artifact's. A single range is served as 206.
func stripMultipleRanges(r *http.Request) {
	if strings.Contains(r.Header.Get("Range"), ",") {
		r.Header.Del("Range")
	}
}

func writeUnknownArtifact(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "unknown artifact")
}

// writeArtifactState adds the artifact state to the error envelope, so a client
// can tell a missing file (404) or a damaged one (409) from an unknown id.
func writeArtifactState(w http.ResponseWriter, status int, code, message string, state store.ArtifactState) {
	var b errorBody
	b.Error.Code, b.Error.Message, b.State = code, message, state
	writeJSON(w, status, b)
}
