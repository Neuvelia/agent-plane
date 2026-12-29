package runtime

import (
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// The abandoned node runs give their observed changes, the out-of-scope finding
// of every scope check and their recorded stray writes (F3.3-Q14).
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
	want := &blastradius.Inherited{ChangedFiles: []string{"seen.go"}, OutOfScope: &blastradius.OutOfScope{Paths: []string{"corrected.go", "left.go", "stray.go"}}}
	if got := facts.inheritedBy("work"); !reflect.DeepEqual(got, want) {
		t.Fatalf("inherited = %+v, want %+v", got, want)
	}
	if evidence, scopeCheck := facts.observed("work"); evidence != nil || scopeCheck != nil {
		t.Fatal("inherited facts stand in for the node's own")
	}
}

// An abandoned attempt without node_evidence, and a scope check that could not
// run, stay missing facts whatever other attempts recorded (F3.3-Q14).
func TestInheritedFactsAreIncompleteWhenAnAttemptRecordedNone(t *testing.T) {
	started := func(attempt events.AttemptID) events.Event {
		return events.Event{NodeID: "work", AttemptID: attempt, Payload: events.AttemptStartedPayload{}}
	}
	nodeStarted := events.Event{NodeID: "work", Payload: events.NodeStartedPayload{}}
	seen := func(attempt events.AttemptID) events.Event {
		return events.Event{NodeID: "work", AttemptID: attempt, Payload: events.NodeEvidencePayload{}}
	}
	check := func(reason string) events.Event {
		return events.Event{NodeID: "work", Payload: events.GateCheckPayload{Kind: events.CheckChangedFilesScope, Reason: reason}}
	}
	for name, test := range map[string]struct {
		log  []events.Event
		want bool
	}{
		"every attempt recorded":            {[]events.Event{started("a"), seen("a"), started("b"), seen("b")}, false},
		"the last one was cut off":          {[]events.Event{started("a"), seen("a"), started("b")}, true},
		"an earlier one recorded none":      {[]events.Event{started("a"), started("b"), seen("b")}, true},
		"a node without a loop was cut off": {[]events.Event{nodeStarted}, true},
		"a node without a loop recorded":    {[]events.Event{nodeStarted, seen("")}, false},
		"the attempt stands for its node":   {[]events.Event{nodeStarted, started("a"), seen("a")}, false},
		"a check could not run":             {[]events.Event{started("a"), seen("a"), check(scopeIndeterminate), check("changed_files_within_scope")}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var facts blastFacts
			for _, event := range test.log {
				facts.inherit(event)
			}
			if got := facts.inheritedBy("work"); got == nil || got.Incomplete != test.want {
				t.Fatalf("inherited = %+v, want incomplete %t", got, test.want)
			}
		})
	}
}
