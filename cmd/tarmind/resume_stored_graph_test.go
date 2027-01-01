package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/store"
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

// longNodeRun is a cut run whose stored graph and log name node c id. rename
// does the same to a graph file.
func longNodeRun(t *testing.T, nodeID string) (s store.Store, work, runID string, rename func(string) string) {
	t.Helper()
	s, work, runID = cutRun(t)
	rename = func(source string) string { return strings.Replace(source, "\n  c:\n", "\n  "+nodeID+":\n", 1) }
	var recorded, renamed string
	rewrite(t, filepath.Join(s.Dir, runID, "graph.yaml"), func(source string) string {
		recorded, renamed = graphVersionOf(t, source), graphVersionOf(t, rename(source))
		return rename(source)
	})
	rewrite(t, filepath.Join(s.Dir, runID, "events.jsonl"), func(log string) string {
		return strings.ReplaceAll(strings.ReplaceAll(log, recorded, renamed), `"node_id":"c"`, `"node_id":"`+nodeID+`"`)
	})
	return s, work, runID, rename
}

// A run whose own graph is no longer accepted is told to start anew: first
// with the file as it was, then also after the file was corrected.
//
// roadmap: F0.2-AC6
func TestResumeOfARunWhoseGraphIsNoLongerAcceptedNeedsANewRun(t *testing.T) {
	s, work, id, rename := longNodeRun(t, strings.Repeat("c", graph.MaxNodeIDLength+1))
	graphPath := filepath.Join(work, "graph.yaml")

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

// The route says the same in its message, under the code whose text in the
// desktop does not advise to try again.
//
// roadmap: F0.2-AC6
func TestResumeAPISaysThatTheRunNeedsANewStart(t *testing.T) {
	s, work, id, rename := longNodeRun(t, strings.Repeat("c", graph.MaxNodeIDLength+1))
	rewrite(t, filepath.Join(work, "graph.yaml"), rename)
	answer := postResume(t, serveStore(t, s), id, `{}`)
	if answer.status != http.StatusUnprocessableEntity || !strings.Contains(answer.body, `"resume_refused"`) || !strings.Contains(answer.body, needsNewRun) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
}

// A refused graph that holds a configured secret is refused for that, since its
// diagnostics could show the value or, where a name is shortened, its start.
func TestRefusedGraphThatHoldsASecretShowsNothingOfIt(t *testing.T) {
	const value = "held-value-0123456789"
	for name, snapshot := range map[string]func(string) string{
		"stored graph": func(source string) string { return source },
		"graph file":   func(string) string { return "{" }, // so that only the file is judged
	} {
		t.Run(name, func(t *testing.T) {
			s, work, id, rename := longNodeRun(t, strings.Repeat("a", 55)+value+strings.Repeat("a", graph.MaxNodeIDLength))
			rewrite(t, filepath.Join(work, "graph.yaml"), rename)
			rewrite(t, filepath.Join(s.Dir, id, "graph.yaml"), snapshot)
			rewrite(t, filepath.Join(s.Dir, id, "resume.json"), func(manifest string) string {
				return regexp.MustCompile(`"redact_env":\s*(null|\[\s*\])`).ReplaceAllString(manifest, `"redact_env":["AP_STORED_SECRET"]`)
			})
			t.Setenv("AP_STORED_SECRET", value)
			code, out, errout := resumeCLI(t, s, id, "--json")
			answer := postResume(t, serveStore(t, s), id, `{}`)
			if code != exitGraph || answer.status != http.StatusUnprocessableEntity {
				t.Fatalf("code=%d status=%d", code, answer.status)
			}
			for _, text := range []string{out + errout, answer.body} {
				if !strings.Contains(text, "redact-env secret") || strings.Contains(text, "held-") {
					t.Errorf("%s", text)
				}
			}
		})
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

// A run stored before network: on counted for the threshold is not resumed:
// the refusal names the node and why, and asks for a new run.
//
// roadmap: F3.9d-AC9
func TestResumeOfARunBelowTheNewNetworkThresholdNeedsANewRun(t *testing.T) {
	s, work, id := cutRun(t)
	// c is the node the cut run still has to start.
	gated := func(source string) string {
		source = strings.Replace(source, "inputs:", "policy: {human_gate_at: L3, defaults: {network: on}}\ninputs:", 1)
		if !strings.Contains(source, "human_gate_at") {
			t.Fatalf("graph not edited: %s", source)
		}
		return source
	}
	var recorded, changed string
	rewrite(t, filepath.Join(s.Dir, id, "graph.yaml"), func(source string) string {
		recorded, changed = graphVersionOf(t, source), graphVersionOf(t, gated(source))
		return gated(source)
	})
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string { return strings.ReplaceAll(log, recorded, changed) })
	rewrite(t, filepath.Join(work, "graph.yaml"), gated)
	before := logBytes(t, s, id)

	code, out, errout := resumeCLI(t, s, id)
	text := out + errout
	for _, part := range []string{humanGateMissing, "network: on", needsNewRun} {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q: code=%d %s", part, code, text)
		}
	}
	if code != exitGraph || logBytes(t, s, id) != before {
		t.Fatalf("code=%d; the log must stay as it was", code)
	}
}
