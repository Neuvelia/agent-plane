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

// The diagnostic says which node, why it is L3 and what to add, and offers no
// higher threshold when there is none.
//
// roadmap: F3.9d-AC9
func TestThresholdDiagnosticSaysWhyTheNodeIsL3(t *testing.T) {
	secretNetwork := gateNode("shell", NodeConfig{"command": "/bin/true", secretEnvKey: map[string]string{"T": "tok"},
		policyKey: map[string]any{"network": "on"}})
	cases := map[string]struct {
		node    NodeDefinition
		message []string
	}{
		"network": {networkShell("on"), []string{`"build" is at L3 (network: on is declared for it`}},
		"both":    {secretNetwork, []string{"L3 (it has secret_env and network: on is declared"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			definition := thresholdGraph("L3", map[string]NodeDefinition{"build": tc.node})
			for _, d := range Validate(definition).Diagnostics {
				if d.Code != humanGateMissingCode {
					continue
				}
				for _, part := range tc.message {
					if !strings.Contains(d.Message, part) {
						t.Fatalf("message %q lacks %q", d.Message, part)
					}
				}
				if d.Suggestion != "add a human node that depends on this node's result" {
					t.Fatalf("suggestion %q", d.Suggestion)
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
