package runtime

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// scopeIndeterminate is the changed_files_scope reason of a check that could
// not inspect Git (internal/gate): the scope check did not run.
const scopeIndeterminate = "changed_files_scope_indeterminate"

// Node types the blast radius table distinguishes, besides nodeTypeAgent and
// nodeTypeShell.
const (
	nodeTypeHuman = "human"
	nodeTypeGate  = "gate"
)

// scopeOutside is the changed_files_scope reason of a check that found changes
// outside the declared scope.
const scopeOutside = "changed_files_outside_scope"

// blastFacts keeps, per node, the recorded facts the blast radius of a later
// approval request reads (F3.9d FR2), over every attempt of the node run: all
// recorded changed files, every out-of-scope finding, and whether an attempt or
// a scope check left a fact out. A later attempt never removes one. It reads the events as
// they entered the trace, so paths are already redacted. Workers append
// events concurrently, hence the mutex; it adds no event.
type blastFacts struct {
	mu sync.Mutex
	// open holds the started attempts that recorded no node_evidence.
	open     map[string]map[events.AttemptID]bool
	evidence map[string]events.NodeEvidencePayload
	scope    map[string]events.GateCheckPayload
	// policy holds the policy records of the node runs, by node ID.
	policy map[string]*policyFacts
	// inherited holds what abandoned node runs recorded, by node ID.
	inherited map[string]*abandonedFacts
}

// observe records the facts of one appended event.
func (f *blastFacts) observe(event events.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch payload := event.Payload.(type) {
	case events.AttemptStartedPayload:
		f.opened(event.NodeID)[event.AttemptID] = true
	case events.NodeEvidencePayload:
		delete(f.open[event.NodeID], event.AttemptID)
		f.addChanges(event.NodeID, payload.ChangedFiles...)
	case events.GateCheckPayload:
		if payload.Kind == events.CheckChangedFilesScope && payload.ChangedFiles != nil {
			f.addScope(event.NodeID, payload)
		}
	case events.PolicyEvaluatedPayload:
		f.policyOf(event.NodeID).evaluated(permissionsOf(payload))
	case events.PolicyViolationPayload:
		f.policyOf(event.NodeID).violated(payload)
	}
}

// opened returns the open attempts of node id; the caller holds the mutex.
func (f *blastFacts) opened(id string) map[events.AttemptID]bool {
	if f.open == nil {
		f.open = map[string]map[events.AttemptID]bool{}
	}
	if f.open[id] == nil {
		f.open[id] = map[events.AttemptID]bool{}
	}
	return f.open[id]
}

// addChanges adds changed files to those of node id; the caller holds the mutex.
func (f *blastFacts) addChanges(id string, files ...events.ChangedFile) {
	if f.evidence == nil {
		f.evidence = map[string]events.NodeEvidencePayload{}
	}
	recorded := f.evidence[id]
	recorded.ChangedFiles = append(recorded.ChangedFiles, files...)
	f.evidence[id] = recorded
}

// addScope keeps the newest scope check of node id, except that a check that
// could not run stays so. The paths a check found outside the scope are
// observed changes; a finding that lists none keeps an empty path. The caller
// holds the mutex.
func (f *blastFacts) addScope(id string, check events.GateCheckPayload) {
	if check.Reason == scopeOutside {
		var found []events.ChangedFile
		for _, item := range check.Evidence {
			if item.Path != "" {
				found = append(found, events.ChangedFile{Path: item.Path, Provenance: string(blastradius.ProvenanceObserved)})
			}
		}
		if len(found) == 0 {
			found = []events.ChangedFile{{Provenance: string(blastradius.ProvenanceObserved)}}
		}
		f.addChanges(id, found...)
	}
	if f.scope == nil {
		f.scope = map[string]events.GateCheckPayload{}
	}
	if previous, ok := f.scope[id]; ok && previous.Reason == scopeIndeterminate {
		check.Reason = scopeIndeterminate
	}
	f.scope[id] = check
}

// observed returns the recorded evidence and scope check of node id; nil
// means none was recorded, which the table reads as a missing fact.
func (f *blastFacts) observed(id string) (*blastradius.Evidence, *blastradius.ScopeCheck) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var evidence *blastradius.Evidence
	if recorded, ok := f.evidence[id]; ok {
		evidence = &blastradius.Evidence{ChangedFiles: make([]blastradius.ChangedFile, 0, len(recorded.ChangedFiles)), Incomplete: len(f.open[id]) > 0}
		for _, file := range recorded.ChangedFiles {
			evidence.ChangedFiles = append(evidence.ChangedFiles, blastradius.ChangedFile{Path: file.Path, Provenance: blastradius.Provenance(file.Provenance)})
		}
		slices.SortFunc(evidence.ChangedFiles, compareChanges)
		evidence.ChangedFiles = slices.Compact(evidence.ChangedFiles)
	}
	var check *blastradius.ScopeCheck
	if recorded, ok := f.scope[id]; ok {
		allowed := append([]string{}, recorded.ChangedFiles.AllowedPaths...)
		check = &blastradius.ScopeCheck{AllowedPaths: allowed, Ran: recorded.Reason != scopeIndeterminate}
	}
	return evidence, check
}

// compareChanges orders changed files by path, then provenance.
func compareChanges(a, b blastradius.ChangedFile) int {
	return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Provenance, b.Provenance))
}

// blastRadius computes the level of the approval request of Human node human
// over its covered set (F3.9d FR3) and maps it to the recorded form. Only
// facts the run holds are inputs; the permissions are those the events of each
// node run record, not the policy of this process.
func (m *runMachine) blastRadius(human string) *events.BlastRadius {
	humans := map[string]bool{}
	for id, node := range m.definition.Nodes {
		humans[id] = node.Type == nodeTypeHuman
	}
	covered := m.upstream.Covered(human, humans)
	nodes := make([]blastradius.Node, 0, len(covered))
	for _, id := range covered {
		nodes = append(nodes, m.blastNode(id))
	}
	return blastRadiusRecord(human, blastradius.Compute(nodes))
}

// blastNode gathers the facts of one covered node from its definition, the
// run's isolation plan and the recorded trace.
func (m *runMachine) blastNode(id string) blastradius.Node {
	definition := m.definition.Nodes[id]
	node := blastradius.Node{ID: id, Kind: blastKind(definition), Inherited: m.facts.inheritedBy(id)}
	switch node.Kind {
	case blastradius.KindAgent:
		node.AllowedPaths = configNames(definition.Config["allowed_paths"])
		node.EnvironmentRefs = configNames(definition.Config["environment_refs"])
		node.SecretEnv = configNames(definition.Config["secret_env"])
		if m.isolation.nodes[id] {
			node.Isolation = blastradius.IsolationWorktree
		}
	case blastradius.KindShell:
		node.SecretEnv = configNames(definition.Config["secret_env"])
	}
	node.Evidence, node.ScopeCheck = m.facts.observed(id)
	m.facts.recordedPolicy(&node)
	return node
}

// blastKind maps a node type to the closed kinds of the table. A type outside
// the set is no kind, which the table fails closed to L3.
func blastKind(node graph.NodeDefinition) blastradius.Kind {
	switch node.Type {
	case nodeTypeAgent:
		return blastradius.KindAgent
	case nodeTypeShell:
		return blastradius.KindShell
	case nodeTypeHuman:
		return blastradius.KindHuman
	case nodeTypeGate:
		if node.Config["kind"] == string(events.CheckTestCommand) {
			return blastradius.KindCommandGate
		}
		return blastradius.KindReadOnlyGate
	}
	return 0
}

// configNames reads a config list of names, or the keys of a mapping
// (secret_env maps a variable name to a secret name). Only names are read,
// never values. A malformed non-empty value yields its text, so it still
// counts as declared and fails closed; validation rejects it before a run.
func configNames(raw any) []string {
	switch value := raw.(type) {
	case nil:
		return nil
	case []string:
		return append([]string{}, value...)
	case []any:
		names := make([]string, 0, len(value))
		for _, item := range value {
			names = append(names, fmt.Sprint(item))
		}
		return names
	case map[string]any:
		return mappingNames(value)
	case map[string]string:
		return mappingNames(value)
	}
	return []string{fmt.Sprint(raw)}
}

// blastRadiusRecord maps a computed result to the event form. A level outside
// the closed set is a defect, mapped defensively to L3 computation_failed
// (F3.9d Failure behavior), named on the Human node human, so the recorded
// value always validates.
func blastRadiusRecord(human string, result blastradius.Result) *events.BlastRadius {
	level := events.BlastRadiusLevel(result.Level.String())
	if level == "" {
		return &events.BlastRadius{Level: events.BlastRadiusL3, Reasons: []events.BlastRadiusReason{{Code: events.BlastRadiusComputationFailed, NodeID: human}}}
	}
	record := &events.BlastRadius{Level: level, Reasons: make([]events.BlastRadiusReason, 0, len(result.Reasons)), OmittedReasons: result.OmittedReasons}
	for _, reason := range result.Reasons {
		record.Reasons = append(record.Reasons, events.BlastRadiusReason{Code: events.BlastRadiusCode(reason.Code), NodeID: reason.NodeID, Path: reason.Path})
	}
	return record
}

func mappingNames[V any](mapping map[string]V) []string {
	names := make([]string, 0, len(mapping))
	for name := range mapping {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
