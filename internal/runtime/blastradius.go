package runtime

import (
	"fmt"
	"sort"
	"sync"

	"agentplane/internal/domain/blastradius"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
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

// blastFacts keeps, per node, the recorded facts the blast radius of a later
// approval request reads (F3.9d FR2): the newest node_evidence and the newest
// changed_files_scope check of the node's own attempts. It reads the events as
// they entered the trace, so paths are already redacted. Workers append
// events concurrently, hence the mutex; it adds no event.
type blastFacts struct {
	mu       sync.Mutex
	evidence map[string]events.NodeEvidencePayload
	scope    map[string]events.GateCheckPayload
	// inherited holds what abandoned node runs recorded, by node ID.
	inherited map[string]*abandonedFacts
}

// observe records the facts of one appended event.
func (f *blastFacts) observe(event events.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch payload := event.Payload.(type) {
	case events.NodeEvidencePayload:
		if f.evidence == nil {
			f.evidence = map[string]events.NodeEvidencePayload{}
		}
		f.evidence[event.NodeID] = payload
	case events.GateCheckPayload:
		if payload.Kind != events.CheckChangedFilesScope || payload.ChangedFiles == nil {
			return
		}
		if f.scope == nil {
			f.scope = map[string]events.GateCheckPayload{}
		}
		f.scope[event.NodeID] = payload
	}
}

// observed returns the recorded evidence and scope check of node id; nil
// means none was recorded, which the table reads as a missing fact.
func (f *blastFacts) observed(id string) (*blastradius.Evidence, *blastradius.ScopeCheck) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var evidence *blastradius.Evidence
	if recorded, ok := f.evidence[id]; ok {
		evidence = &blastradius.Evidence{ChangedFiles: make([]blastradius.ChangedFile, 0, len(recorded.ChangedFiles))}
		for _, file := range recorded.ChangedFiles {
			evidence.ChangedFiles = append(evidence.ChangedFiles, blastradius.ChangedFile{Path: file.Path, Provenance: blastradius.Provenance(file.Provenance)})
		}
	}
	var check *blastradius.ScopeCheck
	if recorded, ok := f.scope[id]; ok {
		allowed := append([]string{}, recorded.ChangedFiles.AllowedPaths...)
		check = &blastradius.ScopeCheck{AllowedPaths: allowed, Ran: recorded.Reason != scopeIndeterminate}
	}
	return evidence, check
}

// blastRadius computes the level of the approval request of Human node human
// over its covered set (F3.9d FR3) and maps it to the recorded form. Only
// facts the run holds are inputs; there is no F3.9 permission data yet (T5),
// so Shell and Agent producers stay at least L2.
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
		if m.isolation.nodes[id] {
			node.Isolation = blastradius.IsolationWorktree
		}
	case blastradius.KindShell:
		node.SecretEnv = configNames(definition.Config["secret_env"])
	}
	node.Evidence, node.ScopeCheck = m.facts.observed(id)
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
