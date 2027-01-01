package blastradius

// inheritedPermissions applies the permission rows to what abandoned node runs
// recorded. It adds nothing to a node at L3 for its own secret_env or
// environment_refs. Own network: on does not stop it: its row can give way to a
// scope violation, and the recorded permission_declared then stands beside that.
// A node whose own permissions are not held gains no permission_unknown, so
// that a graph without a policy reads as before.
func inheritedPermissions(facts producer) []finding {
	recorded, own := facts.node.Inherited.Permissions, facts.node.Permissions
	if code, declared := declarations(facts.node).Code(); recorded == nil || declared && code != CodePermissionDeclared {
		return nil
	}
	abandoned := producer{node: facts.node}
	abandoned.node.Permissions = recorded
	for _, match := range [...]row{declaredL3, permissionDeclared} {
		if found := match(abandoned); found != nil {
			return found
		}
	}
	if recorded.Unheld && own != nil && !own.Unheld {
		return single(L2, CodePermissionUnknown, facts.node.ID)
	}
	return nil
}
