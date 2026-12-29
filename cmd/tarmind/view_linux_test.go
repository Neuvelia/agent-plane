package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The write limit of a Shell in a view is resolved inside that view: a write
// outside it is refused there, and nothing reaches the source checkout.
//
// roadmap: F3.1b-AC7, F3.1b-AC13
func TestLandlockConfinesAShellInItsView(t *testing.T) {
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
