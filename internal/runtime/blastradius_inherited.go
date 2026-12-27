package runtime

import (
	"slices"

	"agentplane/internal/domain/blastradius"
	"agentplane/internal/domain/events"
)

// abandonedFacts is what the abandoned node runs of one node recorded about the
// files they changed, over every attempt (F3.3-Q14). A later attempt or check
// never removes a fact.
type abandonedFacts struct {
	changed []string
	// open holds the started executions that recorded no node_evidence.
	open map[execution]bool
	// unchecked reports a scope check that could not run.
	unchecked bool
	// outside reports a recorded change outside the scope: of a red scope check
	// or an out-of-scope write (paths.write). stray are the recorded paths.
	outside bool
	stray   []string
}

// execution is one attempt of a loop, or a whole node run while it has no
// attempt: a node without a loop never gets one.
type execution struct {
	nodeRun events.NodeRunID
	attempt events.AttemptID
}

// inherit records one event of an abandoned node run.
func (f *blastFacts) inherit(event events.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch payload := event.Payload.(type) {
	case events.NodeStartedPayload:
		f.abandoned(event.NodeID).open[execution{nodeRun: event.NodeRunID}] = true
	case events.AttemptStartedPayload:
		facts := f.abandoned(event.NodeID)
		delete(facts.open, execution{nodeRun: event.NodeRunID})
		facts.open[execution{event.NodeRunID, event.AttemptID}] = true
	case events.NodeEvidencePayload:
		facts := f.abandoned(event.NodeID)
		delete(facts.open, execution{event.NodeRunID, event.AttemptID})
		for _, file := range payload.ChangedFiles {
			if blastradius.Provenance(file.Provenance) == blastradius.ProvenanceObserved {
				facts.changed = append(facts.changed, file.Path)
			}
		}
	case events.GateCheckPayload:
		if payload.Kind == events.CheckChangedFilesScope {
			f.abandoned(event.NodeID).addCheck(payload)
		}
	case events.PolicyViolationPayload:
		if payload.Reason == events.PolicyReasonOutOfScopeWrite {
			facts := f.abandoned(event.NodeID)
			facts.outside = true
			facts.stray = append(facts.stray, payload.Evidence...)
		}
	}
}

// addCheck records one changed_files_scope check.
func (a *abandonedFacts) addCheck(check events.GateCheckPayload) {
	switch check.Reason {
	case events.ReasonOutsideScope:
		paths, _ := check.EvidencePaths()
		a.outside = true
		a.stray = append(a.stray, paths...)
	case scopeIndeterminate:
		a.unchecked = true
	}
}

// abandoned returns the facts of node id; the caller holds the mutex.
func (f *blastFacts) abandoned(id string) *abandonedFacts {
	if f.inherited == nil {
		f.inherited = map[string]*abandonedFacts{}
	}
	if f.inherited[id] == nil {
		f.inherited[id] = &abandonedFacts{open: map[execution]bool{}}
	}
	return f.inherited[id]
}

// inheritedBy returns what node id inherits; nil when no node run of it was
// abandoned with such a fact.
func (f *blastFacts) inheritedBy(id string) *blastradius.Inherited {
	f.mu.Lock()
	defer f.mu.Unlock()
	facts := f.inherited[id]
	if facts == nil {
		return nil
	}
	return &blastradius.Inherited{
		ChangedFiles: slices.Clone(facts.changed), OutOfScope: facts.outside, OutOfScopePaths: slices.Clone(facts.stray),
		Incomplete: facts.unchecked || len(facts.open) > 0,
	}
}
