package blastradius

// Declared is what a graph declares for one node, or its policy record holds,
// that alone makes the node L3. It is the one such rule of the
// policy.human_gate_at threshold and of the approval level (ADR-0078, amendment
// 2026-12-31). SecretEnv is a non-empty Shell or Agent secret_env,
// EnvironmentRefs a non-empty Agent environment_refs, and NetworkOn an
// effective network: on; an undeclared network is not NetworkOn.
type Declared struct {
	SecretEnv       bool
	EnvironmentRefs bool
	NetworkOn       bool
}

// Code returns the reason of the first FR1 row the declarations match; false
// when none of them makes the node L3.
func (d Declared) Code() (Code, bool) {
	switch {
	case d.SecretEnv:
		return CodeSecretAssigned, true
	case d.EnvironmentRefs:
		return CodeEnvironmentRef, true
	case d.NetworkOn:
		return CodePermissionDeclared, true
	}
	return "", false
}
