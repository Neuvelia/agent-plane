package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// roadmap: F3.7c-AC2
func TestExportRouteAnswersTheDocumentWithSafeHeaders(t *testing.T) {
	s, ts := newServer(t, nil)
	var asked []string
	s.Export = func(id string, format ExportFormat) ([]byte, error) {
		asked = append(asked, id+" "+string(format))
		return []byte("doc\n"), nil
	}
	for format, contentType := range map[string]string{"json": "application/json", "csv": "text/csv; charset=utf-8"} {
		resp, body := do(t, ts, "GET", "/runs/"+runID+"/export?format="+format, "", true)
		if resp.StatusCode != http.StatusOK || body != "doc\n" {
			t.Fatalf("%s: %d %q", format, resp.StatusCode, body)
		}
		for header, want := range map[string]string{
			"Content-Type": contentType, "Content-Length": "4", "Content-Disposition": "attachment",
			"X-Content-Type-Options": "nosniff", "Cache-Control": "no-store",
		} {
			if got := resp.Header.Get(header); got != want {
				t.Errorf("%s %s = %q, want %q", format, header, got, want)
			}
		}
	}
	if len(asked) != 2 {
		t.Fatalf("exporter asked %v", asked)
	}
}

// roadmap: F3.7c-AC2
func TestExportRouteRefusesBeforeTheExporterRuns(t *testing.T) {
	s, ts := newServer(t, nil)
	s.Export = func(string, ExportFormat) ([]byte, error) {
		t.Error("the exporter ran for a refused request")
		return nil, nil
	}
	base := "/runs/" + runID + "/export"
	for _, query := range []string{
		"", "?format=", "?format=xml", "?format=JSON", "?format=json&format=csv",
		"?format=json&output=/tmp/x", "?path=/etc/passwd", "?format=json&%zz", "?format=json;x=1",
	} {
		resp, body := do(t, ts, "GET", base+query, "", true)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, body) != "bad_request" {
			t.Errorf("%q: %d %s", query, resp.StatusCode, body)
		}
	}
	for _, id := range []string{"nope", "..%2F..%2Fetc", runID + "x"} {
		resp, body := do(t, ts, "GET", "/runs/"+id+"/export?format=json", "", true)
		if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "not_found" {
			t.Errorf("id %q: %d %s", id, resp.StatusCode, body)
		}
	}
	if resp, _ := do(t, ts, "GET", base+"?format=json", "", false); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token: %d", resp.StatusCode)
	}
	if resp, _ := do(t, ts, "POST", base+"?format=json", "{}", true); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", resp.StatusCode)
	}
}

// roadmap: F3.7c-AC2
func TestExportRouteMapsFailures(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"running": {ErrExportRunning, http.StatusConflict, "run_running"},
		"render":  {fmt.Errorf("%w: boom at /home/x", ErrExportFailed), http.StatusInternalServerError, "internal"},
		"newer":   {&store.UnsupportedSchemaError{}, http.StatusUnprocessableEntity, "unsupported_schema"},
		"unread":  {errors.New("open /home/x/runs: no such file"), http.StatusNotFound, "not_found"},
	} {
		s, ts := newServer(t, nil)
		s.Export = func(string, ExportFormat) ([]byte, error) { return nil, c.err }
		resp, body := do(t, ts, "GET", "/runs/"+runID+"/export?format=csv", "", true)
		if resp.StatusCode != c.status || errorCode(t, body) != c.code {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
		if name != "newer" && containsPath(body) {
			t.Errorf("%s: the answer carries a path: %s", name, body)
		}
	}
}

// roadmap: F3.7c-AC2
func TestExportRouteWithoutAnExporterIsUnavailable(t *testing.T) {
	_, ts := newServer(t, nil)
	resp, body := do(t, ts, "GET", "/runs/"+runID+"/export?format=json", "", true)
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, body) != "unavailable" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

// roadmap: F3.7c-AC2
func TestExportRouteRefusesARunThisServerIsStillExecuting(t *testing.T) {
	s, ts := newServer(t, nil)
	s.Export = func(string, ExportFormat) ([]byte, error) { return []byte("doc"), nil }
	slot := s.Hub.NewSlot(nil)
	if err := slot.Sink(events.Event{RunID: runID, Type: events.RunStarted, Sequence: 1}); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, ts, "GET", "/runs/"+runID+"/export?format=json", "", true)
	if resp.StatusCode != http.StatusConflict || errorCode(t, body) != "run_running" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func errorCode(t *testing.T, body string) string {
	t.Helper()
	var answer errorBody
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("not an error envelope: %q", body)
	}
	return answer.Error.Code
}

func containsPath(body string) bool { return strings.Contains(body, "/home/") }
