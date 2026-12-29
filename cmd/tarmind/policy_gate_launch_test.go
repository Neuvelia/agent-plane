package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// launchGateGraphText is a Shell loop whose producer is /bin/echo and whose
// test_command Gate creates marker when its process starts. With baseline the
// Gate also runs before attempt 1, and is red until marker exists.
func launchGateGraphText(dir, marker string, baseline bool) string {
	before, check := "", `touch "$0"`
	if baseline {
		before = "\n      baseline: {require: red}"
		check = `test -e "$0" || { touch "$0"; exit 1; }`
	}
	return corpusHead + `inputs:
  task: {type: string, required: true}
nodes:
  w:
    type: shell
    config: {command: /bin/echo, args: ["{}"], stdout_json: true, policy: {commands: [/bin/echo]}}
    inputs: {task: {type: string, required: true}}
    outputs: {json: {type: json, required: true}}
    loop:
      max_attempts: 3` + before + `
      gate:
        inputs: {task: {type: string, required: true}, candidate: {type: json}}
        config: {check_id: tests, kind: test_command, command: /bin/sh, args: [-c, '` + check + `', ` + quote(marker) + `], cwd: ` + quote(dir) + `, side_effects: workspace_writes, input: task}
      bindings:
        - {from: node.inputs.task, to: gate.inputs.task}
        - {from: candidate.outputs.json, to: gate.inputs.candidate}
graph_input_bindings:
  - {from: inputs.task, to: w.inputs.task}
edges: []
outputs: {}
`
}

// The node's commands rule governs its test_command Gate: in enforce mode a
// command it does not allow never starts and the node ends policy_blocked.
//
// roadmap: F3.9-AC4
func TestRunEnforceRefusedGateCommandEndsPolicyBlocked(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	testenv.RequireExecutable(t, "/bin/echo")
	for name, baseline := range map[string]bool{"attempt": false, "baseline": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			path := writeGraph(t, launchGateGraphText(dir, marker, baseline))
			code, stdout, stderr := invoke(t, context.Background(), "run", path, "--input", "task=x", "--policy-mode", "enforce", "--json")
			if code != exitRun {
				t.Fatalf("exit = %d, want %d: %s", code, exitRun, stderr)
			}
			document := runDocument(t, stdout)
			if document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked {
				t.Fatalf("failure = %+v, want policy_blocked", document.Failure)
			}
			if got := violations(document); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeBlocked || got[0].Permission != events.PolicyPermissionCommands {
				t.Fatalf("violations = %+v, want one blocked commands", got)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the refused Gate command started")
			}
		})
	}
}

// roadmap: F3.9-AC6
func TestRunAuditRecordsRefusedGateCommand(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	testenv.RequireExecutable(t, "/bin/echo")
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	path := writeGraph(t, launchGateGraphText(dir, marker, false))
	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--input", "task=x", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d: %s", code, exitOK, stderr)
	}
	if got := violations(runDocument(t, stdout)); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeRecorded {
		t.Fatalf("violations = %+v, want one recorded", got)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("audit must not block the Gate: %v", err)
	}
}

// Audit mode records the refusal of the run before attempt 1 on the node run
// and the refusal of the attempt on the attempt; both start the Gate.
//
// roadmap: F3.9-AC6
func TestRunAuditRecordsRefusedGateCommandInBaselineAndAttempt(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	testenv.RequireExecutable(t, "/bin/echo")
	dir := t.TempDir()
	path := writeGraph(t, launchGateGraphText(dir, filepath.Join(dir, "started"), true))
	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--input", "task=x", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d: %s", code, exitOK, stderr)
	}
	var onAttempt []bool
	for _, event := range *runDocument(t, stdout).Events {
		if event.Type != events.PolicyViolation {
			continue
		}
		if got := event.Payload.(events.PolicyViolationPayload).Outcome; got != events.PolicyOutcomeRecorded {
			t.Fatalf("outcome = %q, want recorded", got)
		}
		onAttempt = append(onAttempt, event.AttemptID != "")
	}
	if !slices.Equal(onAttempt, []bool{false, true}) {
		t.Fatalf("violations on an attempt = %v, want the baseline's then the attempt's", onAttempt)
	}
}
