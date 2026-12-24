package runtime

import (
	"reflect"
	"testing"

	"agentplane/internal/domain/blastradius"
	"agentplane/internal/domain/events"
)

// The abandoned node runs give their observed changes, the out-of-scope finding
// of each one's last scope check and their recorded stray writes (F3.3-Q14).
func TestInheritedFactsOfAbandonedNodeRuns(t *testing.T) {
	check := func(nodeRun events.NodeRunID, reason string, path string) events.Event {
		return events.Event{NodeID: "work", NodeRunID: nodeRun, Payload: events.GateCheckPayload{
			Kind: events.CheckChangedFilesScope, Reason: reason, Evidence: []events.GateEvidence{{Path: path}},
		}}
	}
	var facts blastFacts
	for _, event := range []events.Event{
		{NodeID: "work", NodeRunID: "1", Payload: events.NodeEvidencePayload{ChangedFiles: []events.ChangedFile{
			{Path: "seen.go", Provenance: "observed"}, {Path: "claimed.go", Provenance: "reported"},
		}}},
		check("1", events.ReasonOutsideScope, "corrected.go"),
		check("1", "changed_files_within_scope", ""),
		check("2", events.ReasonOutsideScope, "left.go"),
		{NodeID: "work", NodeRunID: "3", Payload: events.PolicyViolationPayload{Reason: events.PolicyReasonOutOfScopeWrite, Evidence: []string{"stray.go"}}},
		{NodeID: "work", NodeRunID: "3", Payload: events.PolicyViolationPayload{Reason: events.PolicyReasonSecretInWorkspace, Evidence: []string{"secret.go"}}},
	} {
		facts.inherit(event)
	}
	want := &blastradius.Inherited{ChangedFiles: []string{"seen.go"}, OutOfScope: true, OutOfScopePaths: []string{"stray.go", "left.go"}}
	if got := facts.inheritedBy("work"); !reflect.DeepEqual(got, want) {
		t.Fatalf("inherited = %+v, want %+v", got, want)
	}
	if evidence, scopeCheck := facts.observed("work"); evidence != nil || scopeCheck != nil {
		t.Fatal("inherited facts stand in for the node's own")
	}
}
