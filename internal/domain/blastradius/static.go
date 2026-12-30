package blastradius

// StaticNode is what a graph file says about one node before anything runs
// (F3.9d FR5). SecretEnv is a non-empty Shell or Agent secret_env;
// EnvironmentRefs is a non-empty Agent environment_refs. No observed fact is an input.
type StaticNode struct {
	Kind            Kind
	SecretEnv       bool
	EnvironmentRefs bool
}

// StaticLevel returns the static level the policy.human_gate_at threshold is
// compared with (F3.9d FR5): secret_env or environment_refs is L3; an Agent or
// Shell producer, or a test_command Gate, is L2; Human and read-only Gate
// nodes are L1. A kind outside the closed set fails closed to L3, as Compute
// does.
func StaticLevel(node StaticNode) Level {
	if node.SecretEnv || node.EnvironmentRefs {
		return L3
	}
	switch node.Kind {
	case KindHuman, KindReadOnlyGate:
		return L1
	case KindAgent, KindShell, KindCommandGate:
		return L2
	}
	return L3
}

// ParseLevel reads the recorded form "L1", "L2" or "L3"; any other text is not
// a level.
func ParseLevel(text string) (Level, bool) {
	for _, level := range []Level{L1, L2, L3} {
		if level.String() == text {
			return level, true
		}
	}
	return 0, false
}
