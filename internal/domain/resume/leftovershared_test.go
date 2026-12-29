package resume

import (
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func checkOf(node string, at int, head string, paths ...string) redCheck {
	payload := events.GateCheckPayload{Kind: events.CheckChangedFilesScope, Verdict: events.CheckRed,
		ChangedFiles: &events.ChangedFilesScopeDetails{BaselineHead: head, AllowedPaths: []string{node + "/**"}}}
	for _, path := range paths {
		payload.Evidence = append(payload.Evidence, events.GateEvidence{Path: path})
	}
	return redCheck{key: nodeRunKey{node, events.NodeRunID(node + "1")}, at: at, payload: payload}
}

func baselines(entries []RetryLeftover) map[string]string {
	found := map[string]string{}
	for _, entry := range entries {
		for _, path := range entry.Paths {
			found[path] = entry.BaselineHead
		}
	}
	return found
}

// The check of a node that is not retried gives the baseline of a path only when no node run
// accepted after it may have changed the path; a retried node's always counts. A path that only the other node's check covers is no leftover of the
// retried one.
func TestEntriesTakeAnOlderBaselineOfAnotherNodeOnlySinceTheLastAcceptedWriter(t *testing.T) {
	checks := []redCheck{
		checkOf("b", 0, baseHead, "own.go"),
		checkOf("a", 1, baseHead, "stale.go", "fresh.go", "theirs.go"),
		checkOf("b", 5, laterHead, "stale.go", "fresh.go", "own.go"),
	}
	accepted := []acceptedRun{{nodeID: "c", at: 3, allowed: []string{"stale.go", "own.go"}}}
	want := map[string]string{"own.go": baseHead, "fresh.go": baseHead, "stale.go": laterHead}
	if got := baselines(entriesOf("b", map[string]bool{"b": true}, checks, accepted)); !reflect.DeepEqual(got, want) {
		t.Fatalf("baselines = %v, want %v", got, want)
	}
}

// Another node's incomplete record looks only outside both scopes: what the
// retried node may write is not covered by its own checks.
func TestAnotherNodesIncompleteRecordWidensOnlyWhereTheRetriedNodeLooks(t *testing.T) {
	older := checkOf("a", 0, baseHead)
	older.payload.ChangedFiles.ScopeRedacted = false
	older.payload.Evidence = []events.GateEvidence{{Omitted: 1}}
	own := checkOf("b", 1, laterHead)
	own.payload.Evidence = older.payload.Evidence
	entries := entriesOf("b", map[string]bool{"b": true}, []redCheck{older, own}, nil)
	if len(entries) != 2 || entries[0].Widens("a/x") || entries[0].Widens("b/x") || !entries[0].Widens("x") ||
		entries[0].BaselineHead != baseHead || !entries[1].Widens("a/x") {
		t.Fatalf("entries = %+v", entries)
	}
}

// With complete records of its own, the retried node looks at its named paths
// only, whatever another node's record omitted.
func TestAnotherNodesIncompleteRecordDoesNotWidenACompleteOne(t *testing.T) {
	older := checkOf("a", 0, baseHead)
	older.payload.Evidence = []events.GateEvidence{{Omitted: 1}}
	entries := entriesOf("b", map[string]bool{"b": true}, []redCheck{older, checkOf("b", 1, laterHead, "x.go")}, nil)
	want := map[string]string{"x.go": baseHead}
	if got := baselines(entries); len(entries) != 1 || !entries[0].Complete || !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v", entries)
	}
}

// Evidence names the accepted work of a node that declares no scope.
func TestPathsNamedByNodeEvidenceAreAcceptedWork(t *testing.T) {
	definition := sharedGraph("a", "b")
	delete(definition.Nodes["a"].Config, "allowed_paths")
	log := newLog().start("a", "a1").add("a", "a1", events.NodeEvidence,
		events.NodeEvidencePayload{ChangedFiles: []events.ChangedFile{{Path: "work.go"}}}).accept("a")
	if got := acceptedBy(acceptedWrites(log.events, definition)["w"], "work.go"); got != "a" {
		t.Fatalf("accepted by %q, want a", got)
	}
}

// A warn-mode node changes a file outside its scope: only its green check says so.
func TestPathsNamedByTheScopeCheckOfAnAcceptedRunAreAcceptedWork(t *testing.T) {
	log := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckGreen, "warned.go").accept("a").
		start("b", "b1").scopeCheck("b", "b1", events.CheckRed, "abandoned.go")
	accepted := acceptedWrites(log.events, sharedGraph("a", "b"))["w"]
	if got := acceptedBy(accepted, "warned.go"); got != "a" {
		t.Fatalf("accepted by %q, want a", got)
	}
	if got := acceptedBy(accepted, "abandoned.go"); got != "" {
		t.Fatalf("accepted by %q, want nobody", got)
	}
}

// An isolated node writes into its worktree, not into the shared workspace.
func TestAnAcceptedIsolatedNodeIsNoWriterOfTheSharedWorkspace(t *testing.T) {
	definition := sharedGraph("a", "b")
	definition.Nodes["a"].Config["isolation"] = "worktree"
	log := newLog().start("a", "a1").accept("a")
	if got := acceptedWrites(log.events, definition); len(got) != 0 {
		t.Fatalf("accepted = %+v", got)
	}
}

// An incomplete record of the retried node does not drop a path that only the
// check of another node names, here inside what the retried node does not look at.
func TestAnIncompleteRecordKeepsThePathsThatOnlyAnotherNodeNames(t *testing.T) {
	older := checkOf("a", 0, baseHead, "theirs.go")
	own := checkOf("b", 1, laterHead)
	own.payload.Evidence = []events.GateEvidence{{Omitted: 1}}
	entries := entriesOf("b", map[string]bool{"b": true}, []redCheck{older, own}, nil)
	want := map[string]string{"theirs.go": baseHead}
	if got := baselines(entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("baselines = %v, want %v", got, want)
	}
}

// The warning says once in how many paths accepted work may be gone.
func TestRestoredWarningGroupsTheAcceptedWorkThatMayBeGone(t *testing.T) {
	node := retriedLeftovers{nodeID: "b", accepted: []acceptedRun{{nodeID: "a", allowed: []string{"src/"}}},
		entries: []RetryLeftover{{Paths: []string{"other.go", "src/x", "src/y"}}}}
	want := `node b: "other.go", "src/x", "src/y" (accepted work of node a may be gone in 2 of these paths)`
	if got := restoredText(node); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}
