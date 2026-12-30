package graph

import "fmt"

// validatePolicy checks the top-level policy and every node's config.policy
// (F3.9 requirements 1-3, A3, A7). Messages name the node and the key and never
// quote an invalid pattern or command (A6).
func (v *definitionValidator) validatePolicy() {
	defaults, defaultsOK := v.validateGraphPolicy()
	for _, nodeID := range v.sortedNodes() {
		node := v.definition.Nodes[nodeID]
		v.rejectEmbeddedGatePolicy(nodeID, node)
		raw, present := node.Config[policyKey]
		if !present {
			continue
		}
		loc := DiagnosticLocation{NodeID: nodeID, Path: mapPath("nodes", nodeID) + ".config.policy"}
		if node.Type != "shell" && node.Type != "agent" {
			v.error("E_POLICY_NODE_TYPE", fmt.Sprintf("node %s is a %s node and cannot declare a policy", quotedKey(nodeID), typeText(node.Type)), loc,
				"remove config.policy; only shell and agent nodes run commands a policy can restrict")
			continue
		}
		reader := &policyReader{}
		permissions := reader.nodePermissions(raw)
		v.reportPolicyProblems(reader.problems, fmt.Sprintf("node %s: policy", quotedKey(nodeID)), loc)
		if len(reader.problems) > 0 || !defaultsOK {
			continue
		}
		for _, key := range widenedKeys(defaults, permissions) {
			v.error("E_POLICY_WIDENS_DEFAULT", fmt.Sprintf("node %s: policy key %s widens the graph default", quotedKey(nodeID), key),
				DiagnosticLocation{NodeID: loc.NodeID, Path: loc.Path + "." + key},
				"a node may only be stricter than policy.defaults: use a subset of the default paths or commands, or off where the default is off")
		}
	}
}

// validateGraphPolicy reports the top-level block's problems and returns its
// defaults; ok is false when the block is unusable for the narrowing check.
func (v *definitionValidator) validateGraphPolicy() (Permissions, bool) {
	reader := &policyReader{}
	policy := reader.graphPolicy(v.definition.Policy)
	v.reportPolicyProblems(reader.problems, "graph policy", DiagnosticLocation{Path: policyKey})
	return policy.Defaults, len(reader.problems) == 0
}

func (v *definitionValidator) reportPolicyProblems(problems []policyProblem, subject string, loc DiagnosticLocation) {
	for _, p := range problems {
		at := loc
		if p.key != "" {
			at.Path += "." + p.key
		}
		v.error(p.code, subject+" "+joinKey(p.key, p.text), at, p.suggestion)
	}
}

// rejectEmbeddedGatePolicy refuses config.policy in a loop's embedded Gate: a
// Gate has no permissions of its own (A3). The command of a test_command Gate
// is held to the shell and commands of the node that carries the loop, and in
// enforce mode to a Shell node's paths.write and network.
func (v *definitionValidator) rejectEmbeddedGatePolicy(nodeID string, node NodeDefinition) {
	if node.Loop == nil {
		return
	}
	if _, present := node.Loop.Gate.Config[policyKey]; present {
		v.error("E_POLICY_NODE_TYPE", fmt.Sprintf("node %s: the loop gate is a gate node and cannot declare a policy", quotedKey(nodeID)),
			DiagnosticLocation{NodeID: nodeID, Path: mapPath("nodes", nodeID) + ".loop.gate.config.policy"},
			"remove policy from the loop gate; declare it on the node itself")
	}
}

// DeclaresExecutionPolicy reports whether a definition declares an execution
// policy: a top-level policy with more than human_gate_at, or a non-empty
// config.policy on any node. A block that holds only the F3.9d threshold does
// not count, because validation applies that threshold in full; a graph that
// declares no execution policy emits no policy event unless it assigns secrets
// (F3.9 requirement 2, "Emission").
func DeclaresExecutionPolicy(definition *Definition) bool {
	for key := range definition.Policy {
		if key != policyKeyHumanGateAt {
			return true
		}
	}
	for _, node := range definition.Nodes {
		raw, present := node.Config[policyKey]
		if present && !emptyPolicyMapping(raw) {
			return true
		}
	}
	return false
}

// emptyPolicyMapping reports whether raw is a mapping without keys, which
// requests nothing; any other value is a declaration (or a validation error).
func emptyPolicyMapping(raw any) bool {
	mapping, ok := policyMapping(raw)
	return ok && len(mapping) == 0
}
