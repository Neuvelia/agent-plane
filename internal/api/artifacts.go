package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
)

// artifactStateBody is the error envelope of the content route plus the state
// the client branches on (F3.5 requirement 9). It never carries a path.
type artifactStateBody struct {
	errorBody
	State store.ArtifactState `json:"state"`
}

func writeArtifactState(w http.ResponseWriter, status int, state store.ArtifactState, code, message string) {
	var body artifactStateBody
	body.Error.Code, body.Error.Message, body.State = code, message, state
	writeJSON(w, status, body)
}

// getArtifact serves one stored artifact (ADR-0074, F3.5 requirement 8). The
// route takes two ids and nothing else: the file name is derived from the
// artifact id, which must be named by an artifact_recorded event of that run,
// and the expected size comes from that event. A file that is a symlink, is not
// the one that was checked, or is not recorded answers 404; a missing file 404
// with state missing; a file whose bytes no longer hash to its id 409 with state
// corrupt and no bytes, before any header of the content is written.
func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) {
	runID, artifactID := r.PathValue("id"), r.PathValue("artifact_id")
	if !store.ValidRunID(runID) || !store.ValidArtifactID(artifactID) {
		writeError(w, http.StatusNotFound, "not_found", "unknown artifact")
		return
	}
	rec, err := s.Store.Read(runID)
	if err != nil {
		writeReadFailure(w, err)
		return
	}
	size, err := store.RecordedArtifactSize(rec.Events, artifactID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "unknown artifact")
		return
	}
	if strings.Contains(r.Header.Get("Range"), ",") {
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "bad_range", "a single byte range is supported")
		return
	}
	file, state, err := s.Store.OpenArtifact(runID, artifactID, size)
	switch {
	case errors.Is(err, store.ErrArtifactUnsafe):
		writeError(w, http.StatusNotFound, "not_found", "unknown artifact")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "the artifact could not be read")
		return
	case state == store.ArtifactMissing:
		writeArtifactState(w, http.StatusNotFound, state, "missing", "the artifact file is missing")
		return
	case state == store.ArtifactCorrupt:
		writeArtifactState(w, http.StatusConflict, state, "corrupt", "the artifact file no longer matches its record")
		return
	}
	defer file.Close()
	h := w.Header()
	h.Set("Content-Type", artifactContentType(rec.Events, artifactID))
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, file)
}

// artifactContentType is text for a log and opaque bytes for any other type;
// nothing is ever served as HTML.
func artifactContentType(log []events.Event, artifactID string) string {
	for _, event := range log {
		if p, ok := event.Payload.(events.ArtifactRecordedPayload); ok && p.ArtifactID == artifactID && p.Type == events.ArtifactLog {
			return "text/plain; charset=utf-8"
		}
	}
	return "application/octet-stream"
}
