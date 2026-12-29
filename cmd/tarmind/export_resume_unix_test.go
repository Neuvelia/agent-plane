//go:build linux || darwin

package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

type exportedAttempt struct {
	Attempt  int    `json:"attempt"`
	Status   string `json:"status"`
	Duration *int64 `json:"duration_ms"`
	Checks   []struct {
		Verdict string `json:"verdict"`
	} `json:"checks"`
}

// loopGraph is a loop node whose Gate rejects its first execution, holds its
// second one, so that the runner can be killed there, and accepts every later
// one.
func loopGraph(t *testing.T, h hold) string {
	t.Helper()
	count := filepath.Join(t.TempDir(), "count")
	gate := "n=$(cat '" + count + "' 2>/dev/null || echo 0); echo $((n+1)) >'" + count + "'; " +
		"case $n in 0) exit 1;; 1) " + h.script() + ";; esac"
	return `schema_version: 0
id: export-resumed-loop
inputs: {}
nodes:
  work:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf '{}'"], stdout_json: true}
    outputs: {json: {type: json, required: true}}
    loop:
      max_attempts: 3
      gate:
        inputs: {candidate: {type: json, required: true}}
        config: {check_id: tests, kind: test_command, command: /bin/sh, args: [-c, ` + strconv.Quote(gate) + `], cwd: ` + strconv.Quote(t.TempDir()) + `, side_effects: none, input: candidate}
      bindings: [{from: candidate.outputs.json, to: gate.inputs.candidate}]
edges: []
outputs: {}
`
}

// roadmap: F3.7-AC2
func TestRunsExportOfAKilledAndResumedLoop(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, loopGraph(t, h)), "--store-dir", dir, "--resumable")
	pid := h.await(t, nil)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	runner.kill()
	s := store.Store{Dir: dir}
	if code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	if code, out, errout := resumeCLI(t, s, id, "--retry", "work"); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}

	code, out, errout := cli(t, "runs", "export", id, "--format", "json", "--store-dir", dir)
	if code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	var document struct {
		Status string `json:"status"`
		Nodes  []struct {
			Attempts []exportedAttempt `json:"attempts"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(out), &document); err != nil || document.Status != "succeeded" || len(document.Nodes) != 1 {
		t.Fatalf("%v: %s", err, out)
	}
	var rows []string
	for _, a := range document.Nodes[0].Attempts {
		verdict := ""
		for _, c := range a.Checks {
			verdict += c.Verdict
		}
		rows = append(rows, strconv.Itoa(a.Attempt)+" "+a.Status+" "+verdict+" timed="+strconv.FormatBool(a.Duration != nil))
	}
	want := []string{"1 rejected red timed=true", "2 cancelled  timed=false", "1 accepted green timed=true"}
	if !slices.Equal(rows, want) {
		t.Fatalf("attempts = %q, want %q\n%s", rows, want, out)
	}

	code, out, errout = cli(t, "runs", "export", id, "--format", "csv", "--store-dir", dir)
	var got []string
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n")[1:] {
		cells := strings.Split(line, ",")
		got = append(got, cells[3]+" "+cells[4])
	}
	if code != exitOK || !slices.Equal(got, []string{"1 rejected", "2 cancelled", "1 accepted"}) {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
}
