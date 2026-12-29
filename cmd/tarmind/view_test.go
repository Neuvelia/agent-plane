package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// viewGraphText is an isolated loop Shell that writes made.txt and a Shell that
// runs script, with extra config keys, in a view of it.
func viewGraphText(source, script, extra string) string {
	writer := strings.ReplaceAll(shellIsolationNode("a", source, "echo from-a > made.txt; printf x"), "GATE_CWD", quote(source))
	return "schema_version: 0\nid: viewed\nunits: [a]\ninputs: {}\nnodes:\n" + writer +
		"  n:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " + quote(script) + "], cwd: " + quote(source) + ", workspace_view: integrated" + extra + "}\n" +
		"    inputs: {after: {type: string, required: true}}\n" +
		"    outputs: {stdout: {type: string, required: true}}\n" +
		"edges:\n  - {from: a.outputs.stdout, to: n.inputs.after}\noutputs: {}\n"
}

// roadmap: F3.1b-AC1, F3.1b-AC7
func TestCLIReportsTheViewsOfARun(t *testing.T) {
	f := newShellIsolationFixture(t)
	path := writeGraph(t, viewGraphText(f.source, "test -f made.txt", ""))
	stdout, stderr, exit := runGolden(t, f.binary, "run", path, "--worktree-root", f.root, "--json")
	if exit != exitOK {
		t.Fatalf("exit %d: %s out=%s", exit, stderr, stdout)
	}
	var document struct {
		Isolation struct {
			Views []cliView `json:"views"`
		} `json:"workspace_isolation"`
	}
	if err := json.Unmarshal(stdout, &document); err != nil {
		t.Fatal(err)
	}
	views := document.Isolation.Views
	if len(views) != 1 || views[0].NodeID != "n" || strings.Join(views[0].Units, ",") != "a" || views[0].Commit == "" || !strings.Contains(views[0].Ref, "/views/n-") {
		t.Fatalf("views %+v in %s", views, stdout)
	}
	if _, err := os.Stat(filepath.Join(f.source, "made.txt")); err == nil {
		t.Fatal("the source checkout holds the file of the unit")
	}
	_, stderr, exit = runGolden(t, f.binary, "run", path, "--worktree-root", f.root)
	if exit != exitOK || !strings.Contains(string(stderr), "view of n: refs/tarmind/") {
		t.Fatalf("exit %d, text: %s", exit, stderr)
	}
}

// The policy record of a node in a view names its root as a worktree, not as
// the directory the graph wrote.
// roadmap: F3.1b-AC7
func TestPolicyRecordsTheRootOfAViewAsAWorktree(t *testing.T) {
	f := newShellIsolationFixture(t)
	path := writeGraph(t, viewGraphText(f.source, "true", `, policy: {paths: {write: ["out/**"]}}`))
	stdout, stderr, exit := runGolden(t, f.binary, "run", path, "--worktree-root", f.root, "--json")
	if exit != exitOK {
		t.Fatalf("exit %d: %s out=%s", exit, stderr, stdout)
	}
	document := runDocument(t, string(stdout))
	for _, e := range *document.Events {
		if e.Type == events.PolicyEvaluated && e.NodeID == "n" {
			if got := e.Payload.(events.PolicyEvaluatedPayload).ScopeRootKind; got != events.PolicyRootWorktree {
				t.Fatalf("scope root kind %q", got)
			}
			return
		}
	}
	t.Fatal("no policy_evaluated for n")
}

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
