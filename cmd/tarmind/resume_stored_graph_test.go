package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func graphVersionOf(t *testing.T, source string) string {
	t.Helper()
	def, err := yamlgraph.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	version, err := graph.SemanticVersion(def, yamlgraph.Marshal)
	if err != nil {
		t.Fatal(err)
	}
	return version
}

// A run whose own graph is no longer accepted is told to start anew: first
// with the file as it was, then also after the file was corrected.
//
// roadmap: F0.2-AC6
func TestResumeOfARunWhoseGraphIsNoLongerAcceptedNeedsANewRun(t *testing.T) {
	s, work, id := cutRun(t)
	graphPath, snapshot := filepath.Join(work, "graph.yaml"), filepath.Join(s.Dir, id, "graph.yaml")
	long := strings.Repeat("c", graph.MaxNodeIDLength+1)
	rename := func(source string) string { return strings.Replace(source, "\n  c:\n", "\n  "+long+":\n", 1) }
	var recorded, renamed string
	rewrite(t, snapshot, func(source string) string {
		recorded, renamed = graphVersionOf(t, source), graphVersionOf(t, rename(source))
		return rename(source)
	})
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		return strings.ReplaceAll(strings.ReplaceAll(log, recorded, renamed), `"node_id":"c"`, `"node_id":"`+long+`"`)
	})

	for name, change := range map[string]func(string) string{"as recorded": rename, "file corrected": func(source string) string { return source }} {
		original := ""
		rewrite(t, graphPath, func(source string) string { original = source; return change(source) })
		code, out, errout := resumeCLI(t, s, id)
		if code != exitGraph || !strings.Contains(out+errout, needsNewRun) || strings.Contains(out+errout, "restore the recorded graph") {
			t.Errorf("%s: code=%d stdout=%s stderr=%s", name, code, out, errout)
		}
		rewrite(t, graphPath, func(string) string { return original })
	}
}

// roadmap: F0.2-AC6
func TestStoredGraphCheck(t *testing.T) {
	source := func(id string) string {
		return "schema_version: 0\nid: g\ninputs: {}\nnodes:\n  " + id + ":\n    type: shell\n    config: {command: \"true\"}\nedges: []\noutputs: {}\n"
	}
	plain, long := source("a"), source(strings.Repeat("a", graph.MaxNodeIDLength+1))
	for name, snapshot := range map[string]string{"accepted": plain, "another version": long, "no graph": "{"} {
		if _, err := checkStoredGraph([]byte(snapshot), graphVersionOf(t, plain)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	var invalid *invalidResumedGraph
	read, err := checkStoredGraph([]byte(long), graphVersionOf(t, long))
	if !errors.As(err, &invalid) || read.def == nil {
		t.Fatalf("a graph over the limit: %v", err)
	}
	for _, d := range invalid.diagnostics {
		if d.Severity == graph.SeverityError && d.Suggestion != needsNewRun {
			t.Errorf("%s suggests %q", d.Code, d.Suggestion)
		}
	}

	var uncoded *resumeRefusedError
	_, err = checkStoredGraph([]byte("%TAG ! tag:yaml.org,2002:\n---\n"+plain), graphVersionOf(t, plain))
	if !errors.As(err, &uncoded) || !strings.HasPrefix(err.Error(), needsNewRun) {
		t.Fatalf("a graph with a directive: %v", err)
	}
}
