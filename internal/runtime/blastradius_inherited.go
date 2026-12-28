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
	// declared is what the policy records declare; unheld tells, per started
	// node run, whether its permissions are not known to be held.
	declared *blastradius.Permissions
	unheld   map[events.NodeRunID]bool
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
		facts := f.abandoned(event.NodeID)
		facts.open[execution{nodeRun: event.NodeRunID}] = true
		facts.started(event.NodeRunID)
	case events.AttemptStartedPayload:
		facts := f.abandoned(event.NodeID)
		facts.started(event.NodeRunID)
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
	case events.PolicyEvaluatedPayload:
		f.abandoned(event.NodeID).evaluated(event.NodeRunID, permissionsOf(payload))
	case events.PolicyViolationPayload:
		f.abandoned(event.NodeID).violated(payload)
	}
}

// started marks a node run as having run; without a policy record its
// permissions are not held.
func (a *abandonedFacts) started(nodeRun events.NodeRunID) {
	if _, known := a.unheld[nodeRun]; !known {
		a.unheld[nodeRun] = true
	}
}

// evaluated records the policy of one node run.
func (a *abandonedFacts) evaluated(nodeRun events.NodeRunID, record blastradius.Permissions) {
	a.unheld[nodeRun] = record.Unheld
	record.Unheld = false // kept per node run
	a.declared = mergePermissions(a.declared, record)
}

// violated records one violation as for a node's own run.
func (a *abandonedFacts) violated(violation events.PolicyViolationPayload) {
	facts := policyFacts{}
	facts.violated(violation)
	a.outside = a.outside || facts.outside
	a.stray = append(a.stray, facts.stray...)
	a.unchecked = a.unchecked || facts.unobserved
}

// permissions is what the abandoned node runs inherit; nil when none started.
func (a *abandonedFacts) permissions() *blastradius.Permissions {
	if a.declared == nil && len(a.unheld) == 0 {
		return nil
	}
	record := blastradius.Permissions{}
	for _, unheld := range a.unheld {
		record.Unheld = record.Unheld || unheld
	}
	return mergePermissions(a.declared, record)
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
		f.inherited[id] = &abandonedFacts{open: map[execution]bool{}, unheld: map[events.NodeRunID]bool{}}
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
		Incomplete: facts.unchecked || len(facts.open) > 0, Permissions: facts.permissions(),
	}
}
