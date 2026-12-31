package graph

import (
	"fmt"
	"strings"
)

// Diagnostics reach the terminal, logs and API responses before the F3.8
// guards look for resolved secret values, so they never echo author text that
// failed the identifier grammar: a value pasted in place of a key could be a
// secret. Text that matches the grammar is graph structure that events already
// carry and is quoted as usual, shortened when it is long (ShownName).

// InvalidIdentifierText stands in for author text that is not shown. Adapters
// that report configuration errors use the same placeholder.
const InvalidIdentifierText = "<invalid identifier>"

// quotedKey quotes key when it matches the identifier grammar and returns
// InvalidIdentifierText otherwise.
func quotedKey(key string) string {
	if validIdentifier(key) {
		return fmt.Sprintf("%q", ShownName(key))
	}
	return InvalidIdentifierText
}

// QuotedIdentifier is author text as adapters' messages carry it: quoted,
// shortened when it is long, or InvalidIdentifierText outside the grammar.
func QuotedIdentifier(text string) string { return quotedKey(text) }

// mapPath addresses key under prefix. An invalid or long key is not echoed, so
// the path names the enclosing collection.
func mapPath(prefix, key string) string {
	if inPath(key) {
		return prefix + "." + key
	}
	return prefix
}

// safeLocation drops a node id that is invalid or long and, for a path inside
// that node, points at the nodes collection instead.
func safeLocation(location DiagnosticLocation) DiagnosticLocation {
	if location.NodeID == "" || inPath(location.NodeID) {
		return location
	}
	location.NodeID = ""
	if location.Path == "nodes" || strings.HasPrefix(location.Path, "nodes.") || strings.HasPrefix(location.Path, "nodes[") {
		location.Path = "nodes"
	}
	return location
}

// fieldPath addresses field of the entry key under prefix, or only the
// enclosing collection when key is invalid or long.
func fieldPath(prefix, key, field string) string {
	if inPath(key) {
		return prefix + "." + key + "." + field
	}
	return prefix
}

// typeText shows a node type unquoted, as messages always have, unless it fails
// the identifier grammar.
func typeText(nodeType string) string {
	if validIdentifier(nodeType) {
		return ShownName(nodeType)
	}
	return InvalidIdentifierText
}
