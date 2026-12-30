package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

// routeAndCommand reads one stored run through the route and through the
// command, to stdout and to a file, and requires the same bytes.
func routeAndCommand(t *testing.T, s *servedAPI, runID string) {
	t.Helper()
	for _, format := range []string{"json", "csv"} {
		status, body := s.call(t, "GET", "/runs/"+runID+"/export?format="+format, "")
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", format, status, body)
		}
		code, stdout, errout := cli(t, "runs", "export", runID, "--format", format, "--store-dir", s.dir)
		if code != exitOK {
			t.Fatalf("%s: runs export code=%d stderr=%s", format, code, errout)
		}
		output := filepath.Join(t.TempDir(), "export."+format)
		if code, _, errout := cli(t, "runs", "export", runID, "--format", format, "--output", output, "--store-dir", s.dir); code != exitOK {
			t.Fatalf("%s: runs export --output code=%d stderr=%s", format, code, errout)
		}
		file, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if body != stdout || body != string(file) {
			t.Fatalf("%s differs\nroute:\n%s\nstdout:\n%s\nfile:\n%s", format, body, stdout, file)
		}
	}
}

// roadmap: F3.7c-AC1
func TestExportRouteBytesEqualRunsExport(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "runs")
	id := storedRun(t, storeDir)
	s := startServe(t, "--store-dir", storeDir)
	before := runDirectoryState(t, filepath.Join(storeDir, id))
	routeAndCommand(t, s, id)
	// roadmap: F3.7c-AC2
	if after := runDirectoryState(t, filepath.Join(storeDir, id)); after != before {
		t.Fatalf("the export changed the run directory\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// A torn last line: both export the readable prefix, marked truncated.
	log, err := os.OpenFile(filepath.Join(storeDir, id, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.WriteString(`{"torn`); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	routeAndCommand(t, s, id)
}

// roadmap: F3.7c-AC2
func TestExportRouteRefusesARunningAndAnUnknownRun(t *testing.T) {
	requireDemoTools(t)
	s := startServe(t)
	graphPath, err := filepath.Abs(filepath.Join("..", "..", ".agents", "graphs", "demo-vertical.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`,"inputs":[]}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if code != http.StatusAccepted || json.Unmarshal([]byte(body), &started) != nil {
		t.Fatalf("%d %s", code, body)
	}
	waitForApproval(t, s.hub) // the run is held open by its human node
	if status, body := s.call(t, "GET", "/runs/"+started.RunID+"/export?format=json", ""); status != http.StatusConflict {
		t.Fatalf("running run: %d %s", status, body)
	}
	if status, body := s.call(t, "GET", "/runs/"+fixtureRunID+"/export?format=json", ""); status != http.StatusNotFound {
		t.Fatalf("unknown run: %d %s", status, body)
	}
	if _, err := (store.Store{Dir: s.dir}).Read(started.RunID); err != nil {
		t.Fatal(err)
	}
}
