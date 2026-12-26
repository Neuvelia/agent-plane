package blastradius

// The producer rows of the F3.9d FR1 table, in evaluation order. Human and
// Gate rows are in evaluate.

// scopeViolation: an observed changed path lies outside the declared scope
// (L3). One reason per such path, so the approver sees each of them.
func scopeViolation(facts producer) []finding {
	if !facts.declared {
		return nil
	}
	var found []finding
	for _, path := range facts.changes {
		if !facts.rules.Allows(path) {
			reason := Reason{Code: CodeScopeViolation, NodeID: facts.node.ID, Path: path}
			found = append(found, finding{level: L3, reason: reason})
		}
	}
	return found
}

// scopeUndeclared: observed changes exist but no scope is declared (L3).
func scopeUndeclared(facts producer) []finding {
	if len(facts.changes) == 0 || facts.declared {
		return nil
	}
	return single(L3, CodeScopeUndeclared, facts.node.ID)
}

// secretAssigned: a Shell node has secret_env (L3). Agent secret_env is
// rejected by graph validation, so only Shell is read.
func secretAssigned(facts producer) []finding {
	if facts.node.Kind != KindShell || len(facts.node.SecretEnv) == 0 {
		return nil
	}
	return single(L3, CodeSecretAssigned, facts.node.ID)
}

// environmentRef: an Agent node has environment_refs (L3).
func environmentRef(facts producer) []finding {
	if facts.node.Kind != KindAgent || len(facts.node.EnvironmentRefs) == 0 {
		return nil
	}
	return single(L3, CodeEnvironmentRef, facts.node.ID)
}

// permissionDeclared: F3.9 declares network, secrets or writes outside the
// workspace (L3).
func permissionDeclared(facts producer) []finding {
	declared := facts.node.Permissions
	if declared == nil || !declared.Network && !declared.Secrets && !declared.WritesOutsideWorkspace {
		return nil
	}
	return single(L3, CodePermissionDeclared, facts.node.ID)
}

// partial reports that an attempt or a scope check left changes unobserved, so
// the observed ones cannot be said to be all there is.
func partial(node Node) bool {
	return node.Evidence != nil && node.Evidence.Incomplete || node.ScopeCheck != nil && !node.ScopeCheck.Ran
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

// factsMissing: no node_evidence, a scope check that could not run, or no F3.9
// data (L2). It fails closed: a producer reaches an L1 row only past it.
func factsMissing(facts producer) []finding {
	node := facts.node
	if node.Evidence == nil || partial(node) {
		return single(L2, CodeFactsMissing, node.ID)
	}
	if node.Permissions == nil {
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
