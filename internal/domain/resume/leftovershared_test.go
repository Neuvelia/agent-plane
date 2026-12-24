package resume

import (
	"reflect"
	"testing"

	"agentplane/internal/domain/events"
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

// The check of another node gives the baseline of a path only when no node run
// accepted after it may have changed the path; the retried node's own always
// counts. A path that only the other node's check covers is no leftover of the
// retried one.
func TestEntriesTakeAnOlderBaselineOfAnotherNodeOnlySinceTheLastAcceptedWriter(t *testing.T) {
	checks := []redCheck{
		checkOf("b", 0, baseHead, "own.go"),
		checkOf("a", 1, baseHead, "stale.go", "fresh.go", "theirs.go"),
		checkOf("b", 5, laterHead, "stale.go", "fresh.go", "own.go"),
	}
	accepted := []acceptedRun{{nodeID: "c", at: 3, allowed: []string{"stale.go", "own.go"}}}
	want := map[string]string{"own.go": baseHead, "fresh.go": baseHead, "stale.go": laterHead}
	if got := baselines(entriesOf("b", checks, accepted)); !reflect.DeepEqual(got, want) {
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
	entries := entriesOf("b", []redCheck{older, own}, nil)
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
	entries := entriesOf("b", []redCheck{older, checkOf("b", 1, laterHead, "x.go")}, nil)
	want := map[string]string{"x.go": baseHead}
	if got := baselines(entries); len(entries) != 1 || !entries[0].Complete || !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v", entries)
	}
}
