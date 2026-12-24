package runtime

import (
	"maps"
	"slices"

	"agentplane/internal/domain/blastradius"
	"agentplane/internal/domain/events"
)

// abandonedFacts is what the abandoned node runs of one node recorded about the
// files they changed (F3.3-Q14).
type abandonedFacts struct {
	changed []string
	// scope is the last changed_files_scope check of each node run.
	scope map[events.NodeRunID]events.GateCheckPayload
	// stray are the paths of recorded out-of-scope writes (paths.write).
	stray []string
}

// inherit records one event of an abandoned node run.
func (f *blastFacts) inherit(event events.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch payload := event.Payload.(type) {
	case events.NodeEvidencePayload:
		facts := f.abandoned(event.NodeID)
		for _, file := range payload.ChangedFiles {
			if blastradius.Provenance(file.Provenance) == blastradius.ProvenanceObserved {
				facts.changed = append(facts.changed, file.Path)
			}
		}
	case events.GateCheckPayload:
		if payload.Kind == events.CheckChangedFilesScope {
			f.abandoned(event.NodeID).scope[event.NodeRunID] = payload
		}
	case events.PolicyViolationPayload:
		if payload.Reason == events.PolicyReasonOutOfScopeWrite {
			facts := f.abandoned(event.NodeID)
			facts.stray = append(facts.stray, payload.Evidence...)
		}
	}
}

// abandoned returns the facts of node id; the caller holds the mutex.
func (f *blastFacts) abandoned(id string) *abandonedFacts {
	if f.inherited == nil {
		f.inherited = map[string]*abandonedFacts{}
	}
	if f.inherited[id] == nil {
		f.inherited[id] = &abandonedFacts{scope: map[events.NodeRunID]events.GateCheckPayload{}}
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
	inherited := &blastradius.Inherited{
		ChangedFiles: slices.Clone(facts.changed), OutOfScope: len(facts.stray) > 0, OutOfScopePaths: slices.Clone(facts.stray),
	}
	for _, nodeRun := range slices.Sorted(maps.Keys(facts.scope)) {
		if check := facts.scope[nodeRun]; check.Reason == events.ReasonOutsideScope {
			paths, _ := check.EvidencePaths()
			inherited.OutOfScope = true
			inherited.OutOfScopePaths = append(inherited.OutOfScopePaths, paths...)
		}
	}
	return inherited
}
