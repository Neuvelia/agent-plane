package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// launchGraphText is one Shell node that creates marker when its process
// starts, under the given config.policy.
func launchGraphText(marker, policy string) string {
	return corpusHead + "inputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'touch \"$0\"', " + quote(marker) + "], policy: " + policy + "}\nedges: []\noutputs: {}\n"
}

func runDocument(t *testing.T, stdout string) cliDocument {
	t.Helper()
	var document cliDocument
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("decode run document: %v\n%s", err, stdout)
	}
	return document
}

func violations(document cliDocument) []events.PolicyViolationPayload {
	var out []events.PolicyViolationPayload
	for _, e := range *document.Events {
		if e.Type == events.PolicyViolation {
			out = append(out, e.Payload.(events.PolicyViolationPayload))
		}
	}
	return out
}

// The composition root enables the launcher check (builtMechanisms): in
// enforce mode a Shell node whose policy refuses its command never starts and
// the run fails with exit code 4 and failure kind policy_blocked (spec
// criterion 8, requirement 16, Open question 4).
//
// roadmap: F3.9-AC4
func TestRunEnforceRefusedLaunchEndsPolicyBlocked(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	for name, policy := range map[string]string{"shell off": "{shell: off}", "command not allowlisted": "{commands: [/bin/true]}"} {
		t.Run(name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "started")
			path := writeGraph(t, launchGraphText(marker, policy))
			code, stdout, stderr := invoke(t, context.Background(), "run", path, "--policy-mode", "enforce", "--json")
			if code != exitRun {
				t.Fatalf("exit = %d, want %d: %s", code, exitRun, stderr)
			}
			document := runDocument(t, stdout)
			if document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked || (*document.Nodes)[0].FailureKind != run.FailurePolicyBlocked {
				t.Fatalf("failure = %+v nodes = %+v, want policy_blocked", document.Failure, *document.Nodes)
			}
			if got := violations(document); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeBlocked {
				t.Fatalf("violations = %+v, want one blocked", got)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the refused command started")
			}
		})
	}
}

// Audit mode records what the launcher would refuse and blocks nothing: the
// command runs, the run succeeds and policy_violation says recorded.
//
// roadmap: F3.9-AC6
func TestRunAuditRecordsRefusedLaunchAndSucceeds(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	marker := filepath.Join(t.TempDir(), "started")
	path := writeGraph(t, launchGraphText(marker, "{shell: off}"))
	code, stdout, stderr := invoke(t, context.Background(), "run", path, "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d: %s", code, exitOK, stderr)
	}
	document := runDocument(t, stdout)
	if got := violations(document); len(got) != 1 || got[0].Outcome != events.PolicyOutcomeRecorded || got[0].Permission != events.PolicyPermissionShell {
		t.Fatalf("violations = %+v, want one recorded shell violation", got)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("audit mode blocked the command: %v", err)
	}
}
