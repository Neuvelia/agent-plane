package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/fields"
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
	t.Parallel()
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
	t.Parallel()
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

// The inspector offers the key where preflight accepts it: on a standalone
// command Gate, not on a Gate inside a loop.
// roadmap: F3.1b-AC12
func TestCatalogueOffersTheViewKeyOnlyWhereItIsAccepted(t *testing.T) {
	offers := func(list []fields.Field) bool {
		for _, field := range list {
			if field.Key == graph.WorkspaceViewKey || slices.ContainsFunc(field.Fields, func(f fields.Field) bool { return f.Key == graph.WorkspaceViewKey }) {
				return true
			}
		}
		return false
	}
	for name, node := range catalogueByType(t) {
		if want := name != "human"; offers(node.Config) != want {
			t.Errorf("node type %s offers the key: %t", name, !want)
		}
		if node.Loop != nil && offers(node.Loop.Gate) {
			t.Errorf("the loop Gate of %s offers the key", name)
		}
	}
}
