package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// F1.4c end to end: `run` with a store, then `runs show` from that store.

// baselineGraph is a Shell loop in dir whose producer appends one line to
// "starts" and creates "done"; check is its test_command script.
func baselineGraph(t *testing.T, dir, check string) string {
	t.Helper()
	text := fmt.Sprintf(`schema_version: 0
id: baseline
inputs:
  task: {type: string, required: true}
nodes:
  fix:
    type: shell
    config: {command: /bin/sh, args: ["-c", "echo x >>starts; touch done"], cwd: %[1]q}
    inputs: {task: {type: string, required: true}}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 2
      baseline: {require: red}
      gate:
        inputs: {task: {type: string, required: true}, candidate: {type: string}}
        config: {check_id: tests, kind: test_command, input: task, command: /bin/sh, args: ["-c", %[2]q], cwd: %[1]q, side_effects: none}
      bindings:
        - {from: node.inputs.task, to: gate.inputs.task}
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
graph_input_bindings:
  - {from: inputs.task, to: fix.inputs.task}
edges: []
outputs: {}
`, dir, check)
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// roadmap: F1.4c-AC1, F1.4c-AC2, F1.4c-AC3
func TestCLIBaselineExitCodeAndRunsShow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses a POSIX shell")
	}
	for _, tc := range []struct {
		name, check, kind, starts string
		exit                      int
		shown                     []string
	}{
		{"green", "exit 0", "baseline_green", "", exitRun, []string{"fix baseline baseline_green (check already passes before any change)"}},
		{"broken", "echo 'sh: t.sh: not found' >&2; exit 127", "check_broken", "", exitRun, []string{"fix baseline check_broken (check exited 127: sh: t.sh: not found; a check that runs a file the change adds must test for it first)", "exit=127"}},
		{"signal", "kill -KILL $$", "executor", "", exitRun, []string{"E_BASELINE_CHECK_SIGNAL: the check before attempt 1 was ended by a signal"}},
		{"red", "test -f done", "", "x\n", exitOK, []string{"fix baseline red\n", "exit=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, store := t.TempDir(), t.TempDir()
			var stdout, stderr bytes.Buffer
			code := runCommand(context.Background(), []string{"run", baselineGraph(t, dir, tc.check), "--input", "task=fix", "--store-dir", store, "--json"}, &stdout, &stderr)
			var doc struct {
				RunID   string                 `json:"run_id"`
				Failure *struct{ Kind string } `json:"failure"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
				t.Fatalf("%v in %s (stderr %s)", err, &stdout, &stderr)
			}
			if code != tc.exit || (tc.kind == "") != (doc.Failure == nil) || doc.Failure != nil && doc.Failure.Kind != tc.kind {
				t.Fatalf("exit %d, %s", code, &stdout)
			}
			starts, err := os.ReadFile(filepath.Join(dir, "starts"))
			if err != nil && !errors.Is(err, os.ErrNotExist) || string(starts) != tc.starts {
				t.Fatalf("producer starts %q (%v), want %q", starts, err, tc.starts)
			}
			var shown, showErr bytes.Buffer
			if code := runCommand(context.Background(), []string{"runs", "show", doc.RunID, "--store-dir", store}, &shown, &showErr); code != exitOK {
				t.Fatalf("runs show exit %d: %s", code, &showErr)
			}
			for _, want := range tc.shown {
				if output := shown.String() + showErr.String(); !strings.Contains(output, want) {
					t.Errorf("runs show lacks %q:\n%s", want, output)
				}
			}
			if tc.kind != "executor" { // a signal gives no classification
				requireStoredBaseline(t, store, doc.RunID)
			}
		})
	}
}

// requireStoredBaseline proves the durable log holds exactly one baseline_check.
func requireStoredBaseline(t *testing.T, store, runID string) {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(store, "*", runID, "events.jsonl"))
	if direct := filepath.Join(store, runID, "events.jsonl"); err == nil && len(found) == 0 {
		found = []string{direct}
	}
	log, readErr := os.ReadFile(found[0])
	if err := errors.Join(err, readErr); err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(log, []byte(`"type":"`+string(events.BaselineCheck)+`"`)); n != 1 {
		t.Fatalf("%d stored baseline_check events, want one", n)
	}
}

func TestEveryBaselineErrorCodeIsExplained(t *testing.T) {
	for _, code := range []string{events.CodeBaselineTimeout, events.CodeBaselineSignal, events.CodeBaselineError} {
		var stdout, stderr bytes.Buffer
		if err := newEventRenderer(&stdout, &stderr, false).nodeFinished("fix", events.NodeFinishedPayload{Status: "failed", FailureKind: "executor", DiagnosticCodes: []string{code}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "  "+code+": the check before attempt 1 ") {
			t.Errorf("%s is shown as %q", code, &stderr)
		}
	}
}
