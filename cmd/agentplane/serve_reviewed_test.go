package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reviewedGraph = "schema_version: 0\nid: reviewed\ninputs: {}\nnodes:\n  ask:\n    type: human\n    config:\n      prompt: go on?\n    outputs:\n      decision: {type: string, required: true}\nedges: []\noutputs: {}\n"

// reviewGraph writes text, grants it and returns the path, the grant and the
// version validate reports for it.
func reviewGraph(t *testing.T, s *servedAPI, text string) (path, grant, version string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "g.yaml")
	writeGraphText(t, path, text)
	field := func(route, body, name string) string {
		status, got := s.call(t, "POST", route, body)
		var out map[string]any
		if err := json.Unmarshal([]byte(got), &out); err != nil {
			t.Fatalf("%s: %d %s", route, status, got)
		}
		value, _ := out[name].(string)
		if value == "" {
			t.Fatalf("%s has no %s: %d %s", route, name, status, got)
		}
		return value
	}
	grant = field("/graphs/grants", `{"path":`+quote(path)+`,"mode":"open"}`, "grant")
	return path, grant, field("/graphs/validate", `{"grant":`+quote(grant)+`}`, "version")
}

func writeGraphText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func startBodyFor(grant, version string) string {
	return `{"graph_grant":` + quote(grant) + `,"graph_version":` + quote(version) + `}`
}

func TestServeRefusesAStartWhenTheGraphIsNotTheReviewedOne(t *testing.T) {
	changed := map[string]string{
		"another graph": strings.Replace(reviewedGraph, "go on?", "something else?", 1),
		"unparseable":   "nodes: [",
	}
	for name, text := range changed {
		t.Run(name, func(t *testing.T) {
			s := startServe(t)
			path, grant, version := reviewGraph(t, s, reviewedGraph)
			writeGraphText(t, path, text)
			status, body := s.call(t, "POST", "/runs", startBodyFor(grant, version))
			if status != http.StatusConflict || !strings.Contains(body, `"graph_changed"`) {
				t.Fatalf("%d %s", status, body)
			}
			if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
				t.Fatalf("a refused start must not create a run: %v", entries)
			}
		})
	}
}

func TestServeStartsTheReviewedGraphAndClientsWithoutAVersion(t *testing.T) {
	s := startServe(t)
	path, grant, version := reviewGraph(t, s, reviewedGraph)
	// Comments and layout are not part of the version.
	writeGraphText(t, path, "# reviewed\n"+reviewedGraph)
	if status, body := s.call(t, "POST", "/runs", startBodyFor(grant, version)); status != http.StatusAccepted {
		t.Fatalf("reviewed: %d %s", status, body)
	}
	writeGraphText(t, path, strings.Replace(reviewedGraph, "go on?", "other?", 1))
	if status, body := s.call(t, "POST", "/runs", `{"graph_grant":`+quote(grant)+`}`); status != http.StatusAccepted {
		t.Fatalf("no version: %d %s", status, body)
	}
}

func TestServeTakesAGraphVersionWithAGrantOnly(t *testing.T) {
	s := startServe(t)
	path, _, version := reviewGraph(t, s, reviewedGraph)
	status, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`,"graph_version":`+quote(version)+`}`)
	if status != http.StatusBadRequest {
		t.Fatalf("%d %s", status, body)
	}
}
