package blastradius

import (
	"cmp"
	"math"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// maxOmitted bounds the count, far above any real one and exact in a client
// that reads JSON numbers as floating point.
const maxOmitted = math.MaxInt32

// addOmitted adds two counts without passing maxOmitted.
func addOmitted(a, b int) int { return min(a, maxOmitted-min(b, maxOmitted)) + min(b, maxOmitted) }

// finding is one reason together with the level of the row that produced it.
type finding struct {
	level  Level
	reason Reason
}

// Compute returns the blast radius of an approval request whose covered nodes
// are nodes (see Dependencies.Covered). Each node is evaluated by the F3.9d
// FR1 table, top-down, first match; the request level is the maximum. Compute
// is total: every input yields a valid, bounded Result. With no covered node
// nothing upstream can have side effects, so the level is L1 with no reasons.
func Compute(nodes []Node) Result {
	var findings []finding
	for _, node := range nodes {
		findings = append(findings, evaluate(node)...)
	}
	result := bounded(findings)
	for _, node := range nodes {
		result.OmittedReasons = addOmitted(result.OmittedReasons, omittedViolations(node))
	}
	return result
}

// omittedViolations counts the changes that recorded violations left out. Which
// they were is unknown, so one that another attempt or the observed changes
// also name is counted again: the count may overstate, never understate.
func omittedViolations(node Node) int {
	count := 0
	if node.OutOfScope != nil {
		count = node.OutOfScope.Omitted
	}
	if node.Inherited != nil && node.Inherited.OutOfScope != nil {
		count = addOmitted(count, node.Inherited.OutOfScope.Omitted)
	}
	return count
}

// evaluate applies the table to one node. A Kind outside the closed set is a
// caller defect, mapped defensively to L3 computation_failed (FR6).
func evaluate(node Node) []finding {
	switch node.Kind {
	case KindHuman, KindReadOnlyGate:
		return single(L1, CodeReadOnly, node.ID)
	case KindCommandGate:
		return single(L2, CodeFactsMissing, node.ID)
	case KindAgent, KindShell:
		return withInherited(node, evaluateProducer(node))
	}
	return single(L3, CodeComputationFailed, node.ID)
}

func single(level Level, code Code, nodeID string) []finding {
	return []finding{{level: level, reason: Reason{Code: code, NodeID: nodeID}}}
}

// bounded orders findings by descending level, then node, code and path, keeps
// MaxReasons of them and counts the rest.
func bounded(findings []finding) Result {
	result := Result{Level: L1}
	for _, f := range findings {
		result.Level = max(result.Level, f.level)
	}
	slices.SortStableFunc(findings, func(a, b finding) int {
		return cmp.Or(
			cmp.Compare(b.level, a.level),
			cmp.Compare(a.reason.NodeID, b.reason.NodeID),
			cmp.Compare(a.reason.Code, b.reason.Code),
			cmp.Compare(a.reason.Path, b.reason.Path),
		)
	})
	// A path can be both observed and inherited.
	findings = slices.Compact(findings)
	if len(findings) > MaxReasons {
		result.OmittedReasons = len(findings) - MaxReasons
		findings = findings[:MaxReasons]
	}
	for _, f := range findings {
		f.reason.Path = truncatePath(f.reason.Path)
		result.Reasons = append(result.Reasons, f.reason)
	}
	return result
}

// withInherited adds the findings of the abandoned node runs to the node's own.
// Only read_only gives way to them: it would claim that nothing was written.
func withInherited(node Node, own []finding) []finding {
	if node.Inherited == nil {
		return own
	}
	added := inheritedFindings(node)
	if len(added) == 0 {
		return own
	}
	own = slices.DeleteFunc(own, func(f finding) bool { return f.reason.Code == CodeReadOnly })
	return append(own, added...)
}

// inheritedFindings applies the rows about changes to the inherited ones and
// adds the recorded out-of-scope finding.
func inheritedFindings(node Node) []finding {
	// The node's own violation is in its own findings; here it would hide the
	// rows about the inherited changes.
	own := node
	own.OutOfScope = nil
	facts := producer{node: own, changes: node.Inherited.ChangedFiles}
	facts.rules, facts.declared = declaredScope(node)
	var found []finding
	for _, match := range [...]row{scopeViolation, scopeUndeclared, inheritedMissing, writesInScope} {
		if found = match(facts); found != nil {
			break
		}
	}
	found = append(found, inheritedPermissions(facts)...)
	if recorded := node.Inherited.OutOfScope; recorded != nil {
		found = append(found, recordedViolations(node.ID, recorded)...)
	}
	return found
}

// inheritedMissing: an abandoned node run left changes unobserved, so the
// observed ones cannot be said to be all there is (L2).
func inheritedMissing(facts producer) []finding {
	if !facts.node.Inherited.Incomplete {
		return nil
	}
	return single(L2, CodeFactsMissing, facts.node.ID)
}

// producer holds the facts of an Agent or Shell node that the rows read.
type producer struct {
	node     Node
	changes  []string // observed changed paths only
	rules    scope.Rules
	declared bool
}

// row is one producer row of the FR1 table; it returns nil when it does not
// match.
type row func(producer) []finding

// evaluateProducer applies the producer rows top-down; when none matches, the
// node recorded an observed, empty change list (read_only). An entry with a
// provenance outside the closed set is a caller defect (computation_failed).
func evaluateProducer(node Node) []finding {
	changes, valid := observedPaths(node.Evidence)
	if !valid {
		return single(L3, CodeComputationFailed, node.ID)
	}
	facts := producer{node: node, changes: changes}
	facts.rules, facts.declared = declaredScope(node)
	rows := [...]row{
		scopeViolation, scopeUndeclared, secretAssigned, environmentRef, permissionDeclared,
		writesInScope, factsMissing, contained,
	}
	for _, match := range rows {
		if found := match(facts); found != nil {
			return found
		}
	}
	return single(L1, CodeReadOnly, node.ID) // last row: an observed, empty change list
}

// observedPaths keeps the observed changed paths; reported entries are claims
// and are ignored (FR2). It reports false for an unknown provenance.
func observedPaths(evidence *Evidence) ([]string, bool) {
	if evidence == nil {
		return nil, true
	}
	var paths []string
	for _, file := range evidence.ChangedFiles {
		switch file.Provenance {
		case ProvenanceObserved:
			paths = append(paths, file.Path)
		case ProvenanceReported:
		default:
			return nil, false
		}
	}
	return paths, true
}

// declaredScope is the changed_files_scope check's allowed paths when such a
// check covered the attempt, otherwise the Agent's allowed_paths. An empty or
// unparseable list declares no scope, so observed changes read L3.
func declaredScope(node Node) (scope.Rules, bool) {
	allowed := node.AllowedPaths
	if node.ScopeCheck != nil {
		allowed = node.ScopeCheck.AllowedPaths
	} else if node.Kind != KindAgent {
		return nil, false
	}
	if len(allowed) == 0 {
		return nil, false
	}
	rules, err := scope.Normalize(allowed)
	return rules, err == nil && len(rules) > 0
}
