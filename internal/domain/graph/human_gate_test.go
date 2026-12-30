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
	secretAgent := gateNode("agent", NodeConfig{"task": "do it", "secret_env": map[string]any{"LOGIN_KEY": "tok"}})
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
		{"L3 secret_env agent without human", "L3", map[string]NodeDefinition{"a": secretAgent}, nil, []string{"a"}}, // roadmap: F3.8-AC5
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

// Rule B: an output fed by the producer is refused while its source does not
// wait for the Human node, and allowed once it is the Human node's decision.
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

// Validation applies the threshold in full, so a block holding only it is not
// an execution policy (no policy event, no permissions report); any other
// top-level key makes it one.
func TestOnlyThresholdIsNotAnExecutionPolicy(t *testing.T) {
	declares := func(policy PolicyConfig) bool {
		definition := thresholdGraph(nil, map[string]NodeDefinition{"c": readOnlyGateNode()})
		definition.Policy = policy
		return DeclaresExecutionPolicy(definition)
	}
	if declares(PolicyConfig{policyKeyHumanGateAt: "L2"}) {
		t.Fatal("a threshold-only policy is an execution policy")
	}
	if !declares(PolicyConfig{policyKeyHumanGateAt: "L2", "mode": "enforce"}) {
		t.Fatal("a policy with mode is not an execution policy")
	}
}

// A Human node on only one of two paths: the other path may end without a
// graph output, but its node may not be the source of one. At L3 the plain Shell in between is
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

// secretShellNode is a Shell node with secret_env, so at L3.
func secretShellNode() NodeDefinition {
	return gateNode("shell", NodeConfig{"command": "/bin/true", secretEnvKey: map[string]string{"T": "tok"}})
}

// waitingNode is a plain Shell node (L2) with a second input j for a Human
// node's decision.
func waitingNode() NodeDefinition {
	node := shellGateNode()
	node.Inputs["j"] = PortDefinition{Type: ValueTypeString}
	return node
}

// approval makes to wait for the decision of human.
func approval(human, to string) EdgeDefinition {
	return EdgeDefinition{From: NodeOutputReference(human + ".outputs.decision"), To: NodeInputReference(to + ".inputs.j")}
}

// humanGateDiagnostics returns the E_POLICY_HUMAN_GATE_MISSING diagnostics.
func humanGateDiagnostics(result ValidationResult) []Diagnostic {
	found := []Diagnostic{}
	for _, d := range result.Diagnostics {
		if d.Code == humanGateMissingCode {
			found = append(found, d)
		}
	}
	return found
}

// Rule B (owner decision 2026-12-20): producer -> human, and producer plus the
// human's decision -> consumer -> graph output. The consumer is below L3, and
// a read-only Gate consumer is below L2, so neither needs a Human of its own.
// roadmap: F3.9d-AC5
func TestThresholdAllowsAnOutputWhoseSourceWaitsForTheHuman(t *testing.T) {
	gate := readOnlyGateNode()
	gate.Inputs["j"] = PortDefinition{Type: ValueTypeString}
	cases := []struct {
		name      string
		threshold string
		producer  NodeDefinition
		consumer  NodeDefinition
	}{
		{"L3 secret_env producer, shell consumer", "L3", secretShellNode(), waitingNode()},
		{"L2 shell producer, read-only gate consumer", "L2", shellGateNode(), gate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			definition := thresholdGraph(tc.threshold, map[string]NodeDefinition{"p": tc.producer, "h": humanGateNode(), "c": tc.consumer},
				link("p", "h"), link("p", "c"), approval("h", "c"))
			definition.Outputs["result"] = OutputDefinition{From: "c.outputs.o"}
			if got := humanGateDiagnostics(Validate(definition)); len(got) != 0 {
				t.Fatalf("a source that waits for the human is refused: %+v", got)
			}
		})
	}
}

// Rule B refuses an output fed by the producer itself (the on_reject: continue
// case: the Human node exists but the output does not wait for it) and one fed
// by a consumer that does not wait. The hint names a change that satisfies it.
// roadmap: F3.9d-AC5
func TestThresholdRefusesAnOutputThatDoesNotWaitForTheHuman(t *testing.T) {
	cases := []struct {
		name   string
		source string
		hint   string
	}{
		{"output from the producer", "p", `take graph output "result" from a node that depends on the decision of a human node`},
		{"output from a consumer that does not wait", "c", `make node "c" depend on the decision of a human node`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			definition := thresholdGraph("L3", map[string]NodeDefinition{"p": secretShellNode(), "h": humanGateNode(), "c": waitingNode()},
				link("p", "h"), link("p", "c"))
			definition.Outputs["result"] = OutputDefinition{From: NodeOutputReference(tc.source + ".outputs.o")}
			got := humanGateDiagnostics(Validate(definition))
			if len(got) != 1 || got[0].Location.NodeID != "p" ||
				!strings.Contains(got[0].Message, `graph output "result", whose source node "`+tc.source+`" does not wait`) ||
				!strings.Contains(got[0].Suggestion, tc.hint) {
				t.Fatalf("diagnostics %+v", got)
			}
		})
	}
}

// Several paths from one producer: each graph output's source is checked on
// its own, and a source reached by a path that skips the Human node is still
// allowed when it waits for the Human node's decision.
// roadmap: F3.9d-AC5
func TestThresholdChecksEachOutputWhenOnlyOnePathWaits(t *testing.T) {
	nodes := func() map[string]NodeDefinition {
		return map[string]NodeDefinition{"p": secretShellNode(), "h": humanGateNode(), "s": shellGateNode(), "waits": waitingNode(), "skips": waitingNode()}
	}
	edges := []EdgeDefinition{link("p", "h"), link("p", "s"), link("s", "waits"), approval("h", "waits"), link("p", "skips")}
	allowed := thresholdGraph("L3", nodes(), edges...)
	allowed.Outputs["approved"] = OutputDefinition{From: "waits.outputs.o"}
	if got := humanGateDiagnostics(Validate(allowed)); len(got) != 0 {
		t.Fatalf("the waiting source is refused: %+v", got)
	}
	both := thresholdGraph("L3", nodes(), edges...)
	both.Outputs["approved"] = OutputDefinition{From: "waits.outputs.o"}
	both.Outputs["raw"] = OutputDefinition{From: "skips.outputs.o"}
	got := humanGateDiagnostics(Validate(both))
	if len(got) != 1 || got[0].Location.NodeID != "p" || !strings.Contains(got[0].Message, `graph output "raw", whose source node "skips"`) {
		t.Fatalf("diagnostics %+v", got)
	}
}

// A graph input binding into the consumer's second input is not a Human
// decision: the consumer does not wait, and the input is no dependent of the
// producer.
// roadmap: F3.9d-AC5
func TestThresholdDoesNotCountAGraphInputBindingAsWaiting(t *testing.T) {
	definition := thresholdGraph("L3", map[string]NodeDefinition{"p": secretShellNode(), "h": humanGateNode(), "c": waitingNode()},
		link("p", "h"), link("p", "c"))
	definition.Inputs["seed"] = InputDefinition{Type: ValueTypeString}
	definition.GraphInputBindings = []GraphInputBindingDefinition{{From: "inputs.seed", To: "c.inputs.j"}}
	definition.Outputs["result"] = OutputDefinition{From: "c.outputs.o"}
	if got := ungated(Validate(definition)); !reflect.DeepEqual(got, []string{"p"}) {
		t.Fatalf("ungated = %v, want [p]", got)
	}
}
