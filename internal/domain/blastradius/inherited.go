package blastradius

// inheritedPermissions applies the permission rows to what abandoned node runs
// recorded. It adds nothing that the node's own rows already say: a node at L3
// for secret_env or environment_refs, and a node whose own permissions are not
// held, so that a graph without a policy reads as before.
func inheritedPermissions(facts producer) []finding {
	recorded, own := facts.node.Inherited.Permissions, facts.node.Permissions
	if recorded == nil || secretAssigned(facts) != nil || environmentRef(facts) != nil {
		return nil
	}
	abandoned := facts.node
	abandoned.Permissions = recorded
	if found := permissionDeclared(producer{node: abandoned}); found != nil {
		return found
	}
	if recorded.Unheld && own != nil && !own.Unheld {
		return single(L2, CodePermissionUnknown, facts.node.ID)
	}
	return nil
}
