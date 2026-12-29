package runtime

import (
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// A later scope check never hides what an earlier attempt's check found: its
// out-of-scope paths stay observed changes and a check that could not run stays
// not run.
// roadmap: F3.9d-AC7
func TestBlastFactsKeepEveryScopeCheck(t *testing.T) {
	check := func(reason string, paths ...string) events.Event {
		payload := events.GateCheckPayload{Kind: events.CheckChangedFilesScope, Reason: reason,
			ChangedFiles: &events.ChangedFilesScopeDetails{AllowedPaths: []string{"src/"}}}
		for _, path := range paths {
			payload.Evidence = append(payload.Evidence, events.GateEvidence{Path: path})
		}
		return events.Event{NodeID: "work", Payload: payload}
	}
	var facts blastFacts
	facts.observe(check("changed_files_outside_scope", "a.go"))
	facts.observe(check(scopeIndeterminate))
	facts.observe(check("changed_files_within_scope"))
	evidence, scopeCheck := facts.observed("work")
	want := []blastradius.ChangedFile{{Path: "a.go", Provenance: blastradius.ProvenanceObserved}}
	if evidence == nil || !slices.Equal(evidence.ChangedFiles, want) || scopeCheck == nil || scopeCheck.Ran {
		t.Fatalf("evidence = %+v, scope check = %+v", evidence, scopeCheck)
	}
}

// A finding whose paths were all left out of the record still counts.
func TestBlastFactsKeepAFindingWithoutPaths(t *testing.T) {
	var facts blastFacts
	facts.observe(events.Event{NodeID: "work", Payload: events.GateCheckPayload{Kind: events.CheckChangedFilesScope,
		Reason: "changed_files_outside_scope", ChangedFiles: &events.ChangedFilesScopeDetails{AllowedPaths: []string{"src/"}}}})
	node := blastradius.Node{ID: "work", Kind: blastradius.KindShell}
	node.Evidence, node.ScopeCheck = facts.observed("work")
	got := blastradius.Compute([]blastradius.Node{node})
	if want := (blastradius.Reason{Code: blastradius.CodeScopeViolation, NodeID: "work"}); got.Level != blastradius.L3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("result = %+v, want L3 with %+v", got, want)
	}
}
