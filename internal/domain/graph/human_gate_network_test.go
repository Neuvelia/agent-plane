package graph

import (
	"reflect"
	"strings"
	"testing"
)

func networkShell(network string) NodeDefinition {
	return gateNode("shell", NodeConfig{"command": "/bin/true", policyKey: map[string]any{"network": network}})
}

// network: on makes a Shell or Agent node L3 for the threshold, declared on the
// node or in policy.defaults; an absent or off network does not.
//
// roadmap: F3.9d-AC9
func TestThresholdReadsDeclaredNetworkOnAsL3(t *testing.T) {
	agentOn := gateNode("agent", NodeConfig{"task": "do it", policyKey: map[string]any{"network": "on"}})
	cases := map[string]struct {
		node     NodeDefinition
		defaults map[string]any
		want     []string
	}{
		"shell on":                     {node: networkShell("on"), want: []string{"a"}},
		"agent on":                     {node: agentOn, want: []string{"a"}},
		"shell on from defaults":       {node: shellGateNode(), defaults: map[string]any{"network": "on"}, want: []string{"a"}},
		"agent on from defaults":       {node: agentGateNode(), defaults: map[string]any{"network": "on"}, want: []string{"a"}},
		"node off over default on":     {node: networkShell("off"), defaults: map[string]any{"network": "on"}, want: []string{}},
		"node off":                     {node: networkShell("off"), want: []string{}},
		"shell absent":                 {node: shellGateNode(), want: []string{}},
		"agent absent":                 {node: agentGateNode(), want: []string{}},
		"read-only gate under default": {node: readOnlyGateNode(), defaults: map[string]any{"network": "on"}, want: []string{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			definition := thresholdGraph("L3", map[string]NodeDefinition{"a": tc.node})
			if tc.defaults != nil {
				definition.Policy[policyKeyDefaults] = tc.defaults
			}
			if got := ungated(Validate(definition)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ungated = %v, want %v", got, tc.want)
			}
			if got := ungated(ValidateDataflow(definition)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("dataflow ungated = %v, want %v", got, tc.want)
			}
		})
	}
}

// The diagnostic says which node, why it is L3 and what to add. It offers no
// higher threshold when there is none, and network: off only for a Shell node
// that this alone takes below the threshold.
//
// roadmap: F3.9d-AC9
func TestThresholdDiagnosticSaysWhyTheNodeIsL3(t *testing.T) {
	secretNetwork := gateNode("shell", NodeConfig{"command": "/bin/true", secretEnvKey: map[string]string{"T": "tok"},
		policyKey: map[string]any{"network": "on"}})
	agentOn := gateNode("agent", NodeConfig{"task": "do it", policyKey: map[string]any{"network": "on"}})
	const addHuman = "add a human node that depends on this node's result"
	const networkOff = ", or set network: off in its config.policy if it needs no network"
	cases := map[string]struct {
		threshold  string
		node       NodeDefinition
		message    string
		suggestion string
	}{
		"network":                 {"L3", networkShell("on"), `"build" is at L3 (network: on is declared for it`, addHuman + networkOff},
		"network at threshold L2": {"L2", networkShell("on"), `"build" is at L3 (network: on is declared for it`, addHuman},
		"agent network":           {"L3", agentOn, `"build" is at L3 (network: on is declared for it`, addHuman},
		"both":                    {"L3", secretNetwork, "L3 (it has secret_env and network: on is declared", addHuman},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			definition := thresholdGraph(tc.threshold, map[string]NodeDefinition{"build": tc.node})
			for _, d := range Validate(definition).Diagnostics {
				if d.Code != humanGateMissingCode {
					continue
				}
				if !strings.Contains(d.Message, tc.message) {
					t.Fatalf("message %q lacks %q", d.Message, tc.message)
				}
				if d.Suggestion != tc.suggestion {
					t.Fatalf("suggestion %q, want %q", d.Suggestion, tc.suggestion)
				}
				return
			}
			t.Fatal("no diagnostic")
		})
	}
}

// Rule B holds for such a node like for any other: a Human node covers it, and
// an output that does not wait for the Human node is refused.
//
// roadmap: F3.9d-AC9
func TestThresholdCoversANetworkNodeByAHumanNode(t *testing.T) {
	definition := thresholdGraph("L3", map[string]NodeDefinition{"s": networkShell("on"), "h": humanGateNode()}, link("s", "h"))
	if got := ungated(Validate(definition)); len(got) != 0 {
		t.Fatalf("covered node refused: %v", got)
	}
	definition.Outputs["result"] = OutputDefinition{From: "s.outputs.o"}
	if got := ungated(Validate(definition)); !reflect.DeepEqual(got, []string{"s"}) {
		t.Fatalf("bypassing output: %v", got)
	}
}
