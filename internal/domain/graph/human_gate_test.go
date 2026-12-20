package graph

import (
	"reflect"
	"strings"
	"testing"
)

// gateNode returns a node of type nodeType with one string input i and one
// string output o; a human node gets its decision output instead.
func gateNode(nodeType string, config NodeConfig) NodeDefinition {
	node := NodeDefinition{Type: nodeType, Config: config, Inputs: map[string]PortDefinition{"i": {Type: ValueTypeString}}}
	if nodeType == nodeTypeHuman {
		node.Outputs = map[string]PortDefinition{"decision": {Type: ValueTypeString, Required: true}}
		return node
	}
	node.Outputs = map[string]PortDefinition{"o": {Type: ValueTypeString}}
	return node
}

func shellGateNode() NodeDefinition { return gateNode("shell", NodeConfig{"command": "/bin/true"}) }
func agentGateNode() NodeDefinition { return gateNode("agent", NodeConfig{"task": "do it"}) }
func humanGateNode() NodeDefinition { return gateNode(nodeTypeHuman, NodeConfig{"prompt": "ok?"}) }
func readOnlyGateNode() NodeDefinition {
	return gateNode(nodeTypeGate, NodeConfig{"check_id": "c", "kind": "json_predicate"})
}

func link(from, to string) EdgeDefinition {
	return EdgeDefinition{From: NodeOutputReference(from + ".outputs.o"), To: NodeInputReference(to + ".inputs.i")}
}

func thresholdGraph(threshold any, nodes map[string]NodeDefinition, edges ...EdgeDefinition) *Definition {
	definition := &Definition{
		SchemaVersion: SchemaVersionV0, ID: "g", Inputs: map[string]InputDefinition{},
		Nodes: nodes, Edges: append([]EdgeDefinition{}, edges...), Outputs: map[string]OutputDefinition{},
	}
	if threshold != nil {
		definition.Policy = PolicyConfig{policyKeyHumanGateAt: threshold}
	}
	return definition
}

// ungated lists, sorted, the nodes an E_POLICY_HUMAN_GATE_MISSING names.
func ungated(result ValidationResult) []string {
	nodes := []string{}
	for _, d := range result.Diagnostics {
		if d.Code == humanGateMissingCode {
			nodes = append(nodes, d.Location.NodeID)
		}
	}
	return nodes
}

// roadmap: F3.9d-AC5
func TestThresholdRequiresDownstreamHuman(t *testing.T) {
	secretShell := gateNode("shell", NodeConfig{"command": "/bin/true", secretEnvKey: map[string]string{"T": "tok"}})
	refAgent := gateNode("agent", NodeConfig{"task": "do it", "environment_refs": []any{"gh"}})
	cases := []struct {
		name      string
		threshold string
		nodes     map[string]NodeDefinition
		edges     []EdgeDefinition
		want      []string
	}{
		{"L2 agent without human", "L2", map[string]NodeDefinition{"a": agentGateNode()}, nil, []string{"a"}},
		{"L2 shell into human", "L2", map[string]NodeDefinition{"s": shellGateNode(), "h": humanGateNode()}, []EdgeDefinition{link("s", "h")}, []string{}},
		{"L2 agent -> gate -> human", "L2", map[string]NodeDefinition{"a": agentGateNode(), "c": readOnlyGateNode(), "h": humanGateNode()},
			[]EdgeDefinition{link("a", "c"), link("c", "h")}, []string{}},
		{"L2 agent -> shell -> human", "L2", map[string]NodeDefinition{"a": agentGateNode(), "s": shellGateNode(), "h": humanGateNode()},
			[]EdgeDefinition{link("a", "s"), link("s", "h")}, []string{}},
		{"L2 producer after the human", "L2", map[string]NodeDefinition{"a": agentGateNode(), "h": humanGateNode(), "s": shellGateNode()},
			[]EdgeDefinition{link("a", "h"), {From: "h.outputs.decision", To: "s.inputs.i"}}, []string{"s"}},
		{"L2 read-only gate alone is L1", "L2", map[string]NodeDefinition{"c": readOnlyGateNode()}, nil, []string{}},
		{"L3 plain producers are below", "L3", map[string]NodeDefinition{"a": agentGateNode(), "s": shellGateNode()}, nil, []string{}},
		{"L3 secret_env shell without human", "L3", map[string]NodeDefinition{"s": secretShell}, nil, []string{"s"}},
		{"L3 environment_refs agent without human", "L3", map[string]NodeDefinition{"a": refAgent}, nil, []string{"a"}},
		{"L3 secret_env shell into human", "L3", map[string]NodeDefinition{"s": secretShell, "h": humanGateNode()}, []EdgeDefinition{link("s", "h")}, []string{}},
		{"cycle without human ends", "L2", map[string]NodeDefinition{"a": shellGateNode(), "b": shellGateNode()},
			[]EdgeDefinition{link("a", "b"), link("b", "a")}, []string{"a", "b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Validate(thresholdGraph(tc.threshold, tc.nodes, tc.edges...))
			if got := ungated(result); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ungated = %v, want %v; diagnostics %+v", got, tc.want, result.Diagnostics)
			}
		})
	}
}

// roadmap: F3.9d-AC5
func TestThresholdDiagnosticNamesNodeAndKey(t *testing.T) {
	result := Validate(thresholdGraph("L2", map[string]NodeDefinition{"build": shellGateNode()}))
	if len(ungated(result)) != 1 {
		t.Fatalf("diagnostics %+v", result.Diagnostics)
	}
	for _, d := range result.Diagnostics {
		if d.Code != humanGateMissingCode {
			continue
		}
		if d.Severity != SeverityError || d.Location.Path != "nodes.build" ||
			!strings.Contains(d.Message, `"build"`) || !strings.Contains(d.Message, "policy.human_gate_at") || !strings.Contains(d.Message, "L2") {
			t.Fatalf("diagnostic does not name node, level and key: %+v", d)
		}
	}
}

// FR5: a Human node approves the result "before any graph output".
// roadmap: F3.9d-AC5
func TestThresholdRejectsAGraphOutputThatBypassesTheHuman(t *testing.T) {
	definition := thresholdGraph("L2", map[string]NodeDefinition{"a": agentGateNode(), "s": shellGateNode(), "h": humanGateNode()},
		link("a", "h"), link("a", "s"))
	definition.Outputs["result"] = OutputDefinition{From: "s.outputs.o"}
	result := Validate(definition)
	if got := ungated(result); !reflect.DeepEqual(got, []string{"a", "s"}) {
		t.Fatalf("ungated = %v; diagnostics %+v", got, result.Diagnostics)
	}
	for _, d := range result.Diagnostics {
		if d.Code == humanGateMissingCode && !strings.Contains(d.Message, `graph output "result"`) {
			t.Fatalf("diagnostic does not name the output: %+v", d)
		}
	}
	definition.Outputs = map[string]OutputDefinition{"decision": {From: "h.outputs.decision"}}
	definition.Edges = []EdgeDefinition{link("a", "h")}
	definition.Nodes = map[string]NodeDefinition{"a": agentGateNode(), "h": humanGateNode()}
	if got := ungated(Validate(definition)); len(got) != 0 {
		t.Fatalf("an output behind the human is gated, got %v", got)
	}
}

// roadmap: F3.9d-AC5
func TestGraphWithoutThresholdOrBelowItValidatesAsBefore(t *testing.T) {
	nodes := func() map[string]NodeDefinition {
		return map[string]NodeDefinition{"a": shellGateNode(), "b": shellGateNode()}
	}
	without := Validate(thresholdGraph(nil, nodes(), link("a", "b")))
	below := Validate(thresholdGraph("L3", nodes(), link("a", "b")))
	if !without.Valid() || !reflect.DeepEqual(without, below) {
		t.Fatalf("without key %+v\nbelow threshold %+v", without.Diagnostics, below.Diagnostics)
	}
}

func TestThresholdValueOutsideL2AndL3IsRejectedWithoutEcho(t *testing.T) {
	for _, value := range []any{"L1", "L4", "l2", "", 2, true, []any{"L2"}, pastedSecret} {
		result := Validate(thresholdGraph(value, map[string]NodeDefinition{"a": agentGateNode()}))
		if got := policyCodes(result); !reflect.DeepEqual(got, []string{"E_POLICY_VALUE_INVALID"}) {
			t.Fatalf("%v: codes %v", value, got)
		}
		d := result.Diagnostics[0]
		if d.Location.Path != "policy.human_gate_at" || !strings.Contains(d.Message, "must be L2 or L3") || strings.Contains(d.Message, pastedSecret) {
			t.Fatalf("%v: %+v", value, d)
		}
	}
}

func TestThresholdIsReadIntoThePolicy(t *testing.T) {
	policy, err := ReadGraphPolicy(PolicyConfig{policyKeyHumanGateAt: "L3"})
	if err != nil || policy.HumanGateAt.String() != "L3" || policy.Mode != PolicyModeAudit {
		t.Fatalf("policy %+v, err %v", policy, err)
	}
	if policy, _ := ReadGraphPolicy(nil); policy.HumanGateAt != 0 {
		t.Fatalf("no threshold read as %v", policy.HumanGateAt)
	}
}

// Validation applies the threshold in full, so a block holding only it does
// not get the F3.9a T4 warning; any other top-level key still does.
func TestOnlyThresholdDoesNotWarnPolicyNotEvaluated(t *testing.T) {
	warns := func(policy PolicyConfig) bool {
		definition := thresholdGraph(nil, map[string]NodeDefinition{"c": readOnlyGateNode()})
		definition.Policy = policy
		for _, d := range Validate(definition).Diagnostics {
			if d.Code == policyNotEvaluatedCode {
				return true
			}
		}
		return false
	}
	if warns(PolicyConfig{policyKeyHumanGateAt: "L2"}) {
		t.Fatal("a threshold-only policy warns")
	}
	if !warns(PolicyConfig{policyKeyHumanGateAt: "L2", "mode": "enforce"}) {
		t.Fatal("a policy with mode does not warn")
	}
}

// A Human node on only one of two paths: the other path may end without a
// graph output, but may not reach one. At L3 the plain Shell in between is
// below the threshold, so only the producer is named.
// roadmap: F3.9d-AC5
func TestThresholdChecksEveryPathFromTheNode(t *testing.T) {
	nodes := func() map[string]NodeDefinition {
		return map[string]NodeDefinition{
			"a": gateNode("agent", NodeConfig{"task": "do it", "environment_refs": []any{"gh"}}),
			"s": shellGateNode(), "h": humanGateNode(),
		}
	}
	deadEnd := thresholdGraph("L3", nodes(), link("a", "h"), link("a", "s"))
	if got := ungated(Validate(deadEnd)); len(got) != 0 {
		t.Fatalf("a second path without a graph output is ungated: %v", got)
	}
	exposed := thresholdGraph("L3", nodes(), link("a", "h"), link("a", "s"))
	exposed.Outputs["result"] = OutputDefinition{From: "s.outputs.o"}
	if got := ungated(Validate(exposed)); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("ungated = %v, want [a]", got)
	}
}

// A graph input binding feeds a node; it is no dependent and no Human node.
// roadmap: F3.9d-AC5
func TestThresholdIgnoresGraphInputBindings(t *testing.T) {
	definition := thresholdGraph("L2", map[string]NodeDefinition{"s": shellGateNode(), "h": humanGateNode()}, link("s", "h"))
	definition.Inputs["seed"] = InputDefinition{Type: ValueTypeString}
	definition.GraphInputBindings = []GraphInputBindingDefinition{{From: "inputs.seed", To: "s.inputs.i"}}
	if got := ungated(Validate(definition)); len(got) != 0 {
		t.Fatalf("ungated = %v", got)
	}
	definition.Edges = nil
	if got := ungated(Validate(definition)); !reflect.DeepEqual(got, []string{"s"}) {
		t.Fatalf("a graph input binding counted as a gate: ungated = %v", got)
	}
}

// The graph types map to the static table: a test_command Gate is L2 and a
// type outside the closed set fails closed to L3.
// roadmap: F3.9d-AC5
func TestThresholdStaticLevelOfGateKindsAndUnknownTypes(t *testing.T) {
	cases := []struct {
		name      string
		threshold string
		node      NodeDefinition
		want      []string
	}{
		{"test_command gate at L2", "L2", gateNode(nodeTypeGate, NodeConfig{"check_id": "c", "kind": gateKindTestCommand}), []string{"x"}},
		{"test_command gate below L3", "L3", gateNode(nodeTypeGate, NodeConfig{"check_id": "c", "kind": gateKindTestCommand}), []string{}},
		{"unknown type at L3", "L3", gateNode("robot", nil), []string{"x"}},
		{"empty secret_env stays L2", "L3", gateNode("shell", NodeConfig{"command": "/bin/true", secretEnvKey: map[string]any{}}), []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ungated(Validate(thresholdGraph(tc.threshold, map[string]NodeDefinition{"x": tc.node}))); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ungated = %v, want %v", got, tc.want)
			}
		})
	}
}
