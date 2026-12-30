package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/store"
)

// Run export route (F3.7c, ADR-0100): GET /runs/{id}/export?format=json|csv
// answers the export format v1 document of one stored run (ADR-0075), the bytes
// `runs export` produces. It reads only, takes no path and no body.

// ExportFormat is a format of the run export.
type ExportFormat string

// The formats of export format v1.
const (
	ExportJSON ExportFormat = "json"
	ExportCSV  ExportFormat = "csv"
)

// contentType is the media type of a document; empty for any other value.
func (f ExportFormat) contentType() string {
	switch f {
	case ExportJSON:
		return "application/json"
	case ExportCSV:
		return "text/csv; charset=utf-8"
	}
	return ""
}

// ExportFunc renders one stored run. It returns ErrExportRunning for a run that
// is running or starting, an error wrapping ErrExportFailed when the document
// cannot be built, and otherwise the store's read error.
type ExportFunc func(runID string, format ExportFormat) ([]byte, error)

var (
	// ErrExportRunning refuses the export of a run that has not finished (F3.7
	// requirement 2): a live run has no stable summary.
	ErrExportRunning = errors.New("run is still running; export after it finishes")
	// ErrExportFailed marks a run that was read and could not be rendered.
	ErrExportFailed = errors.New("could not build the export")
)

func (s *Server) exportRun(w http.ResponseWriter, r *http.Request) {
	format, ok := exportFormat(r.URL.RawQuery)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", `the query must be format=json or format=csv`)
		return
	}
	id := r.PathValue("id")
	if !store.ValidRunID(id) {
		writeError(w, http.StatusNotFound, "not_found", "unknown run")
		return
	}
	if s.Export == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "export is not available")
		return
	}
	if s.executing(id) {
		writeExportFailure(w, ErrExportRunning)
		return
	}
	doc, err := s.Export(id, format)
	if err != nil {
		writeExportFailure(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", format.contentType())
	h.Set("Content-Length", strconv.Itoa(len(doc)))
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(doc) // the client went away: nothing to report to it
}

// exportFormat accepts a query of exactly one format parameter.
func exportFormat(rawQuery string) (ExportFormat, bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query) != 1 || len(query["format"]) != 1 {
		return "", false
	}
	format := ExportFormat(query["format"][0])
	return format, format.contentType() != ""
}

// executing reports whether this server's own work on the run has not returned,
// also where the store cannot tell (no run lock on the platform).
func (s *Server) executing(runID string) bool {
	live, ok := s.Hub.Live(runID)
	if !ok {
		return false
	}
	var summary store.Summary
	describeLive(&summary, live)
	return summary.Status == store.StatusRunning
}

func writeExportFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrExportRunning):
		writeError(w, http.StatusConflict, "run_running", ErrExportRunning.Error())
	case errors.Is(err, ErrExportFailed):
		writeError(w, http.StatusInternalServerError, "internal", ErrExportFailed.Error())
	default:
		writeReadFailure(w, err)
	}
}
