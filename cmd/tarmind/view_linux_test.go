package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The write limit of a Shell in a view is resolved inside that view: a write
// outside it is refused there, and nothing reaches the source checkout.
//
// roadmap: F3.1b-AC7
func TestLandlockConfinesAShellInItsView(t *testing.T) {
	t.Parallel()
	requireLandlock(t)
	f := newShellIsolationFixture(t)
	const policy = `, policy: {paths: {write: ["out/**"]}}`
	for name, tc := range map[string]struct {
		script string
		exit   int
		kind   run.FailureKind
	}{
		"inside":  {"mkdir -p out; test -f made.txt && echo x > out/a.txt", exitOK, ""},
		"outside": {"echo x > stray.txt", exitRun, run.FailureExecutor},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeGraph(t, viewGraphText(f.source, tc.script, policy))
			stdout, stderr, exit := runGolden(t, f.binary, "run", path, "--worktree-root", f.root, "--policy-mode", "enforce", "--json")
			if exit != tc.exit {
				t.Fatalf("exit = %d, want %d: %s\n%s", exit, tc.exit, stderr, stdout)
			}
			document := runDocument(t, string(stdout))
			if state := viewWriteState(t, document); !state.Applied {
				t.Errorf("paths_write = %+v, want applied", state)
			}
			if tc.kind != "" && (document.Failure == nil || document.Failure.Kind != tc.kind || document.Failure.NodeID != "n") {
				t.Errorf("failure = %+v, want %s of n", document.Failure, tc.kind)
			}
			for _, name := range []string{"out", "stray.txt"} {
				if _, err := os.Stat(filepath.Join(f.source, name)); err == nil {
					t.Errorf("the source checkout holds %s", name)
				}
			}
		})
	}
}

// A Shell in a view with network: off has no network and still reads the files
// of the view through Git.
//
// roadmap: F3.1b-AC7
func TestNetworkOffInAView(t *testing.T) {
	t.Parallel()
	requireNetworkNamespaces(t)
	f := newShellIsolationFixture(t)
	script := "if " + loopbackListener(t) + " 2>/dev/null; then exit 1; fi; test -f made.txt && git status >/dev/null"
	text := strings.Replace(viewGraphText(f.source, script, ", policy: {network: off}"), "n:\n    type: shell\n    config: {command: /bin/sh,", "n:\n    type: shell\n    config: {command: /bin/bash,", 1)
	stdout, stderr, exit := runGolden(t, f.binary, "run", writeGraph(t, text), "--worktree-root", f.root, "--policy-mode", "enforce", "--json")
	if exit != exitOK {
		t.Fatalf("exit = %d: %s\n%s", exit, stderr, stdout)
	}
}

// viewWriteState is what the run recorded about the write limit of node n.
func viewWriteState(t *testing.T, document cliDocument) events.PolicyPermission {
	t.Helper()
	for _, e := range *document.Events {
		if e.Type != events.PolicyEvaluated || e.NodeID != "n" {
			continue
		}
		for _, permission := range e.Payload.(events.PolicyEvaluatedPayload).Permissions {
			if permission.Name == events.PolicyPermissionPathsWrite {
				return permission
			}
		}
	}
	t.Fatal("no policy_evaluated with paths_write for n")
	return events.PolicyPermission{}
}
