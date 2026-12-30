package graph

import (
	"fmt"
	"strings"
)

// MaxNodeIDLength is the longest node ID a graph may declare, in characters.
// The identifier grammar is ASCII, so that is also its length in bytes.
const MaxNodeIDLength = 128

// NodeIDTooLongCode reports a node ID longer than MaxNodeIDLength.
const NodeIDTooLongCode = "E_NODE_ID_TOO_LONG"

const (
	// longName is the longest name a message or a path carries whole. Other
	// names than node IDs have no limit of their own, but one name can be
	// repeated in many diagnostics.
	longName = MaxNodeIDLength
	// keptName is how much of a longer name a message keeps.
	keptName = 64
)

// ShownName is name as messages carry it: whole up to MaxNodeIDLength bytes,
// else its start followed by "...". In a dotted reference (NODE.outputs.PORT)
// each part is treated so. Names are identifiers, hence ASCII.
func ShownName(name string) string {
	if len(name) <= longName {
		return name
	}
	parts := strings.Split(name, ".")
	for i, part := range parts {
		if len(part) > longName {
			parts[i] = part[:keptName] + "..."
		}
	}
	return strings.Join(parts, ".")
}

// shownChain joins node IDs in dependency order.
func shownChain(ids []string) string {
	shown := make([]string, len(ids))
	for i, id := range ids {
		shown[i] = ShownName(id)
	}
	return strings.Join(shown, " -> ")
}

// inPath reports whether key can stand as a segment of a diagnostic path.
func inPath(key string) bool {
	return len(key) <= longName && validIdentifier(key)
}

// validateNodeIDLength reports a node ID over the limit. This is the one
// diagnostic that carries the ID whole, so an editor can find the node; every
// other one shortens it and leaves it out of its location.
func (v *definitionValidator) validateNodeIDLength(nodeID string) {
	if len(nodeID) <= MaxNodeIDLength || !validIdentifier(nodeID) {
		return
	}
	v.diagnostics = append(v.diagnostics, Diagnostic{
		Severity:   SeverityError,
		Code:       NodeIDTooLongCode,
		Message:    fmt.Sprintf("node id %q is longer than %d characters", ShownName(nodeID), MaxNodeIDLength),
		GraphID:    v.graphID(),
		Location:   DiagnosticLocation{NodeID: nodeID, Path: "nodes." + nodeID},
		Suggestion: fmt.Sprintf("use a node id of at most %d characters and update the references to it", MaxNodeIDLength),
	})
}
