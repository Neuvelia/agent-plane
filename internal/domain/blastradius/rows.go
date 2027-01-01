package blastradius

// The producer rows of the F3.9d FR1 table, in evaluation order. Human and
// Gate rows are in evaluate.

// scopeViolation: an observed changed path lies outside the declared scope, or
// an out_of_scope_write violation was recorded (L3). The violation counts
// whatever the declared scope allows, since paths.write may differ from it. One
// reason per path, so the approver sees each of them.
func scopeViolation(facts producer) []finding {
	var found []finding
	for _, path := range facts.changes {
		if facts.declared && !facts.rules.Allows(path) {
			found = append(found, violationAt(facts.node.ID, path))
		}
	}
	if recorded := facts.node.OutOfScope; recorded != nil {
		found = append(found, recordedViolations(facts.node.ID, recorded)...)
	}
	return found
}

// recordedViolations is one finding per recorded path, and one without a path
// when a violation recorded none.
func recordedViolations(nodeID string, recorded *OutOfScope) []finding {
	found := make([]finding, 0, len(recorded.Paths)+1)
	for _, path := range recorded.Paths {
		found = append(found, violationAt(nodeID, path))
	}
	if recorded.Pathless || len(recorded.Paths) == 0 {
		found = append(found, violationAt(nodeID, ""))
	}
	return found
}

func violationAt(nodeID, path string) finding {
	return finding{level: L3, reason: Reason{Code: CodeScopeViolation, NodeID: nodeID, Path: path}}
}

// scopeUndeclared: observed changes exist but no scope is declared (L3).
func scopeUndeclared(facts producer) []finding {
	if len(facts.changes) == 0 || facts.declared {
		return nil
	}
	return single(L3, CodeScopeUndeclared, facts.node.ID)
}

// declaredL3: the node declares what alone makes it L3 (Declared): secret_env,
// an Agent's environment_refs, or network: on in its policy record.
func declaredL3(facts producer) []finding {
	code, declared := declarations(facts.node).Code()
	if !declared {
		return nil
	}
	return single(L3, code, facts.node.ID)
}

// declarations reads the declarations of a covered producer.
func declarations(node Node) Declared {
	return Declared{
		SecretEnv:       len(node.SecretEnv) > 0,
		EnvironmentRefs: node.Kind == KindAgent && len(node.EnvironmentRefs) > 0,
		NetworkOn:       node.Permissions != nil && node.Permissions.Network,
	}
}

// permissionDeclared: the policy record assigns secrets or has a write root
// that could not be held (L3). network: on is declaredL3's row.
func permissionDeclared(facts producer) []finding {
	declared := facts.node.Permissions
	if declared == nil || !declared.Secrets && !declared.WritesOutsideWorkspace {
		return nil
	}
	return single(L3, CodePermissionDeclared, facts.node.ID)
}

// partial reports that an attempt, a scope check or a paths.write scan left
// changes unobserved, so the observed ones cannot be said to be all there is.
func partial(node Node) bool {
	return node.Unobserved || node.Evidence != nil && node.Evidence.Incomplete || node.ScopeCheck != nil && !node.ScopeCheck.Ran
}

// writesInScope: observed changes, all in scope, in the shared workspace (L2),
// unless the facts are partial. Any isolation value other than worktree counts
// as shared.
func writesInScope(facts producer) []finding {
	if len(facts.changes) == 0 || facts.node.Isolation == IsolationWorktree || partial(facts.node) {
		return nil
	}
	return single(L2, CodeWritesInScope, facts.node.ID)
}

// factsMissing: no node_evidence, a check or scan that could not run, no F3.9
// data, or permissions that nothing holds (L2). It fails closed: a producer
// reaches an L1 row only past it.
func factsMissing(facts producer) []finding {
	node := facts.node
	if node.Evidence == nil || partial(node) {
		return single(L2, CodeFactsMissing, node.ID)
	}
	if node.Permissions == nil || node.Permissions.Unheld {
		return single(L2, CodePermissionUnknown, node.ID)
	}
	return nil
}

// contained: observed changes, all in scope, inside isolation: worktree (L1).
func contained(facts producer) []finding {
	if len(facts.changes) == 0 {
		return nil
	}
	return single(L1, CodeContained, facts.node.ID)
}
