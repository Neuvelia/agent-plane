package graph

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// longNodeGraph has one node with the given ID and many required inputs that
// nothing provides, so each of them is one more diagnostic about that node.
func longNodeGraph(id string, inputs int) *Definition {
	ports := map[string]PortDefinition{}
	for i := range inputs {
		ports[fmt.Sprintf("in%d", i)] = PortDefinition{Type: ValueTypeString, Required: true}
	}
	return &Definition{
		ID: "g", Inputs: map[string]InputDefinition{}, Edges: []EdgeDefinition{}, Outputs: map[string]OutputDefinition{},
		Nodes: map[string]NodeDefinition{id: {Type: "shell", Inputs: ports}},
	}
}

// roadmap: F0.2-AC5
func TestNodeIDLengthLimit(t *testing.T) {
	at := Validate(longNodeGraph(strings.Repeat("a", MaxNodeIDLength), 0))
	if len(at.Diagnostics) != 0 {
		t.Fatalf("an id at the limit: %+v", at.Diagnostics)
	}

	id := strings.Repeat("a", MaxNodeIDLength+1)
	over := Validate(longNodeGraph(id, 0))
	if len(over.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", over.Diagnostics)
	}
	got := over.Diagnostics[0]
	want := Diagnostic{
		Severity: SeverityError, Code: "E_NODE_ID_TOO_LONG", GraphID: "g",
		Message:    `node id "` + strings.Repeat("a", 64) + `..." is longer than 128 characters`,
		Location:   DiagnosticLocation{NodeID: id, Path: "nodes." + id},
		Suggestion: "use a node id of at most 128 characters and update the references to it",
	}
	if got != want {
		t.Fatalf("diagnostic = %+v, want %+v", got, want)
	}
}

// roadmap: F0.2-AC5
func TestLongNodeIDIsCarriedOnceHoweverMuchIsWrongWithTheNode(t *testing.T) {
	const size, inputs = 100_000, 500
	id := strings.Repeat("a", size)
	definition := longNodeGraph(id, inputs)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result := Validate(definition)
	runtime.ReadMemStats(&after)

	// Carrying the ID in every diagnostic would take size*inputs = 50 MB.
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 5_000_000 {
		t.Errorf("Validate allocated %d bytes", allocated)
	}
	if len(result.Diagnostics) != inputs+1 {
		t.Fatalf("diagnostics = %d, want %d", len(result.Diagnostics), inputs+1)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if limit := 2*size + 1000*inputs; len(encoded) > limit {
		t.Fatalf("output is %d bytes, want at most %d", len(encoded), limit)
	}
}

// roadmap: F0.2-AC6
func TestLongNamesAreShortenedInDiagnostics(t *testing.T) {
	long := strings.Repeat("n", 5*MaxNodeIDLength)
	text := PortDefinition{Type: ValueTypeString, Required: true}
	shell := func(config NodeConfig) NodeDefinition {
		return NodeDefinition{Type: "shell", Config: config, Inputs: map[string]PortDefinition{long: text}, Outputs: map[string]PortDefinition{long: text}}
	}
	ref := func(node, kind string) string { return node + "." + kind + "." + long }
	definition := &Definition{
		ID:     long,
		Inputs: map[string]InputDefinition{long: {Type: ValueTypeNumber}, "y" + long: {Type: ValueTypeString}},
		Nodes: map[string]NodeDefinition{
			"first": shell(NodeConfig{"secret_env": map[string]any{"TOKEN": "token"}}),
			long:    shell(nil),
			"count": {Type: "shell", Inputs: map[string]PortDefinition{long: {Type: ValueTypeNumber}}},
			"ask":   {Type: "agent", Inputs: map[string]PortDefinition{long: text}},
			"human": {Type: "human", Config: NodeConfig{"on_reject": "continue"}, Outputs: map[string]PortDefinition{"decision": text}},
		},
		Edges: []EdgeDefinition{
			{From: NodeOutputReference(ref("first", "outputs")), To: NodeInputReference("count.inputs." + long)},
			{From: NodeOutputReference(ref("first", "outputs")), To: NodeInputReference(ref(long, "inputs"))},
			{From: NodeOutputReference(ref(long, "outputs")), To: NodeInputReference(ref("ask", "inputs"))},
			{From: NodeOutputReference(ref(long, "outputs")), To: NodeInputReference(ref("first", "inputs"))},
			{From: NodeOutputReference(ref("gone"+long, "outputs")), To: NodeInputReference(ref("first", "inputs"))},
			{From: "human.outputs.decision", To: NodeInputReference(ref(long, "inputs"))},
		},
		GraphInputBindings: []GraphInputBindingDefinition{
			{From: GraphInputReference("inputs." + long), To: NodeInputReference(ref(long, "inputs"))},
			{From: GraphInputReference("inputs.x" + long), To: NodeInputReference(ref("first", "inputs") + "x")},
		},
		Outputs: map[string]OutputDefinition{long: {From: NodeOutputReference(ref(long, "outputs"))}},
		Secrets: map[string]SecretDefinition{"token": {SecretRef: "env/TOKEN"}},
		Policy:  PolicyConfig{"human_gate_at": "L2"},
	}

	result := Validate(definition)

	codes := map[string]bool{}
	for _, d := range result.Diagnostics {
		codes[d.Code] = true
		if d.Code == NodeIDTooLongCode {
			continue
		}
		for _, carried := range []string{d.Message, d.Suggestion, d.GraphID, d.Location.Path, d.Location.NodeID} {
			if strings.Contains(carried, strings.Repeat("n", MaxNodeIDLength+1)) {
				t.Errorf("%s carries a long name whole: %.200q", d.Code, carried)
			}
		}
	}
	for _, code := range []string{"E_BINDING_TYPE_MISMATCH", "E_GRAPH_CYCLE", "E_SECRET_FLOWS_TO_AGENT", "E_HUMAN_REJECT_UNROUTED", "E_POLICY_HUMAN_GATE_MISSING", "E_EDGE_SOURCE_NODE_NOT_FOUND"} {
		if !codes[code] {
			t.Errorf("the graph no longer raises %s: %v", code, codes)
		}
	}
}

// An ID outside the grammar is never carried whole, also when it is long: the
// length rule adds nothing to what the grammar rule reports.
//
// roadmap: F0.2-AC6
func TestAnInvalidLongNodeIDIsNotCarried(t *testing.T) {
	result := Validate(longNodeGraph("A"+strings.Repeat("a", MaxNodeIDLength), 0))
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "E_IDENTIFIER_INVALID" {
		t.Fatalf("diagnostics = %.500v", result.Diagnostics)
	}
	if got := result.Diagnostics[0].Location; got != (DiagnosticLocation{Path: "nodes"}) {
		t.Fatalf("location = %.500v", got)
	}
}

// The node ID limit covers enrolled units too: there is no second bound.
//
// roadmap: F0.2-AC5
func TestAnOverLongUnitIDIsReportedOnce(t *testing.T) {
	id := strings.Repeat("a", 300)
	definition := longNodeGraph(id, 0)
	definition.Nodes[id] = NodeDefinition{Type: "shell", Loop: &LoopDefinition{}}
	definition.Units = []string{id}
	for _, d := range Validate(definition).Diagnostics {
		if d.Code == "E_UNIT_INVALID" {
			t.Fatalf("diagnostics = %.500v", d)
		}
	}
}

// Paths built once per binding or Gate input do not copy the node ID each time.
//
// roadmap: F0.2-AC5
func TestLoopRulesCarryALongNodeIDOnce(t *testing.T) {
	const size, inputs = 100_000, 500
	id := strings.Repeat("a", size)
	definition := longNodeGraph(id, 0)
	node := definition.Nodes[id]
	gate := LoopGateDefinition{Config: NodeConfig{"kind": "test_command"}, Inputs: map[string]PortDefinition{}}
	loop := &LoopDefinition{Baseline: &LoopBaseline{Require: BaselineRequireRed}}
	node.Outputs = map[string]PortDefinition{"out": {Type: ValueTypeString}}
	for i := range inputs {
		name := fmt.Sprintf("in%d", i)
		gate.Inputs[name] = PortDefinition{Type: ValueTypeString, Required: true}
		loop.Bindings = append(loop.Bindings, LoopBinding{From: "candidate.outputs.out", To: "gate.inputs." + name}, LoopBinding{From: "nowhere", To: "gate.inputs." + name})
	}
	loop.Gate, node.Loop = gate, loop
	definition.Nodes[id] = node

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	Validate(definition)
	runtime.ReadMemStats(&after)

	// One copy of the ID per binding would take over 100 MB.
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 10_000_000 {
		t.Errorf("Validate allocated %d bytes", allocated)
	}
}

// roadmap: F0.2-AC6
func TestShownName(t *testing.T) {
	atLimit, over := strings.Repeat("a", MaxNodeIDLength), strings.Repeat("b", MaxNodeIDLength+1)
	cut := strings.Repeat("b", 64) + "..."
	for name, want := range map[string]string{
		"plain":                     "plain",
		atLimit:                     atLimit,
		over:                        cut,
		over + ".outputs.stdout":    cut + ".outputs.stdout",
		atLimit + ".inputs." + over: atLimit + ".inputs." + cut,
	} {
		if got := ShownName(name); got != want {
			t.Errorf("ShownName(%q) = %q, want %q", name, got, want)
		}
	}
}
