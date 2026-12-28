package blastradius

import (
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Level is an ordered blast radius level: L1 < L2 < L3. The zero value is not
// a level; Compute never returns it.
type Level int

// The three v0 levels (ADR-0078 decision 1).
const (
	L1 Level = iota + 1
	L2
	L3
)

// String returns the recorded form "L1", "L2" or "L3", and "" for a value
// outside the closed set.
func (l Level) String() string {
	switch l {
	case L1:
		return "L1"
	case L2:
		return "L2"
	case L3:
		return "L3"
	}
	return ""
}

// Code is a reason code from the closed list of F3.9d FR6.
type Code string

// Reason codes, one per row of the FR1 decision table plus the defensive
// computation_failed.
const (
	CodeReadOnly           Code = "read_only"
	CodeContained          Code = "contained"
	CodeWritesInScope      Code = "writes_in_scope"
	CodeScopeViolation     Code = "scope_violation"
	CodeScopeUndeclared    Code = "scope_undeclared"
	CodeSecretAssigned     Code = "secret_assigned"
	CodeEnvironmentRef     Code = "environment_ref"
	CodePermissionDeclared Code = "permission_declared"
	CodePermissionUnknown  Code = "permission_unknown"
	CodeFactsMissing       Code = "facts_missing"
	CodeComputationFailed  Code = "computation_failed"
)

// Bounds of a Result (F3.9d FR6): as many reasons as an approval request has
// context items, and paths no longer than one approval context value.
const (
	MaxReasons   = events.MaxApprovalContextItems
	MaxPathBytes = events.MaxApprovalContextValue
)

// Reason names the node a level came from and the table row that matched.
// Path is set only for scope_violation: a workspace-relative path, truncated
// to MaxPathBytes. Reasons never carry values.
type Reason struct {
	Code   Code
	NodeID string
	Path   string
}

// Result is the level of one approval request: the maximum over the covered
// nodes, at most MaxReasons reasons ordered by descending level, and the count
// of reasons left out.
type Result struct {
	Level          Level
	Reasons        []Reason
	OmittedReasons int
}

// truncatePath cuts path to at most MaxPathBytes without splitting a UTF-8
// sequence.
func truncatePath(path string) string {
	if len(path) <= MaxPathBytes {
		return path
	}
	cut := MaxPathBytes
	for cut > 0 && !utf8.RuneStart(path[cut]) {
		cut--
	}
	return path[:cut]
}
