//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// roadmap: F3.9-AC1, F3.9-AC15
func TestWindowsEnforceRejectsPathsAndNetwork(t *testing.T) {
	for name, policy := range map[string]string{
		events.PolicyPermissionPathsWrite: "{paths: {write: [out]}}",
		events.PolicyPermissionNetwork:    "{network: off}",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "out"), 0o700); err != nil {
				t.Fatal(err)
			}
			path := writeGraph(t, corpusHead+"inputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: cmd.exe, cwd: "+quote(dir)+
				", args: [/d, /c, mkdir, started], policy: "+policy+"}\nedges: []\noutputs: {}\n")
			marker := filepath.Join(dir, "started")
			exit, stdout, stderr := invoke(t, t.Context(), "run", path, "--policy-mode", "enforce", "--json")
			if exit != exitGraph || !strings.Contains(stdout+stderr, "policy_unenforceable") || strings.Contains(stdout, `"type":"run_started"`) {
				t.Fatalf("enforce exit %d: %s %s", exit, stdout, stderr)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("expected no marker after refusal, got %v", err)
			}
			exit, stdout, stderr = invoke(t, t.Context(), "run", path, "--policy-mode", "audit", "--json")
			if _, err := os.Stat(marker); exit != exitOK || err != nil {
				t.Fatalf("audit exit %d, marker %v: %s %s", exit, err, stdout, stderr)
			}
			requireWindowsUnobserved(t, runDocument(t, stdout), name)
		})
	}
}

func requireWindowsUnobserved(t *testing.T, document cliDocument, permission string) {
	t.Helper()
	if document.Events == nil {
		t.Fatal("no audit events")
	}
	for _, event := range *document.Events {
		if event.Type != events.PolicyEvaluated {
			continue
		}
		policy := event.Payload.(events.PolicyEvaluatedPayload)
		for _, decision := range policy.Permissions {
			if decision.Name == permission && decision.Requested && !decision.Applied && decision.State == events.PolicyStateUnobserved {
				return
			}
		}
	}
	t.Fatalf("audit must report %s as unobserved and unapplied", permission)
}
