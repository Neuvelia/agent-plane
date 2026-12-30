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
	// referenceParts is the most dot-separated parts a graph reference has.
	referenceParts = 3
)

// ShownName is name as messages carry it: whole up to MaxNodeIDLength
// characters, else its start followed by "...". In a dotted reference
// (NODE.outputs.PORT or inputs.NAME) each part is treated so; text with more
// parts than a reference has is treated as one name.
func ShownName(name string) string {
	if len(name) <= longName {
		return name
	}
	parts := strings.Split(name, ".")
	if len(parts) > referenceParts {
		return cutName(name)
	}
	for i, part := range parts {
		parts[i] = cutName(part)
	}
	return strings.Join(parts, ".")
}

// cutName shortens one name between two characters, never inside one.
func cutName(name string) string {
	characters, cut := 0, 0
	for i := range name {
		if characters == keptName {
			cut = i
		}
		characters++
	}
	if characters <= longName {
		return name
	}
	return name[:cut] + "..."
}

// MemberPath addresses key under prefix in a diagnostic path. An invalid or
// long key is left out, so the path stops at the collection.
func MemberPath(prefix, key string) string { return mapPath(prefix, key) }

// FieldPath addresses field of the entry key under prefix, or only the
// collection when key is invalid or long.
func FieldPath(prefix, key, field string) string { return fieldPath(prefix, key, field) }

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
