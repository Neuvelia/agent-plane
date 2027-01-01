package blastradius

import "testing"

// roadmap: F3.9d-AC5
func TestStaticLevelFollowsTheGraphFacts(t *testing.T) {
	cases := []struct {
		name string
		node StaticNode
		want Level
	}{
		{"shell with secret_env", StaticNode{Kind: KindShell, Declared: Declared{SecretEnv: true}}, L3},
		{"agent with secret_env", StaticNode{Kind: KindAgent, Declared: Declared{SecretEnv: true}}, L3},
		{"agent with environment_refs", StaticNode{Kind: KindAgent, Declared: Declared{EnvironmentRefs: true}}, L3},
		{"agent producer", StaticNode{Kind: KindAgent}, L2},
		{"shell producer", StaticNode{Kind: KindShell}, L2},
		{"test_command gate", StaticNode{Kind: KindCommandGate}, L2},
		{"read-only gate", StaticNode{Kind: KindReadOnlyGate}, L1},
		{"human", StaticNode{Kind: KindHuman}, L1},
		{"unknown kind fails closed", StaticNode{}, L3},
	}
	for _, tc := range cases {
		if got := StaticLevel(tc.node); got != tc.want {
			t.Errorf("%s: StaticLevel = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseLevelAcceptsOnlyTheRecordedForms(t *testing.T) {
	for _, level := range []Level{L1, L2, L3} {
		if got, ok := ParseLevel(level.String()); !ok || got != level {
			t.Errorf("ParseLevel(%q) = %v, %v", level.String(), got, ok)
		}
	}
	for _, text := range []string{"", "l2", "L0", "L4", "2", " L2"} {
		if _, ok := ParseLevel(text); ok {
			t.Errorf("ParseLevel(%q) accepted", text)
		}
	}
}
