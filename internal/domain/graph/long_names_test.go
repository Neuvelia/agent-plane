package graph

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const longRunOfNames = 5 * MaxNodeIDLength

// assertShortened fails when a diagnostic carries more than MaxNodeIDLength
// characters of one long name. Only E_NODE_ID_TOO_LONG may.
func assertShortened(t *testing.T, diagnostics []Diagnostic) map[string]bool {
	t.Helper()
	whole := strings.Repeat("n", MaxNodeIDLength+1)
	codes := map[string]bool{}
	for _, d := range diagnostics {
		codes[d.Code] = true
		if d.Code == NodeIDTooLongCode {
			continue
		}
		for _, carried := range []string{d.Message, d.Suggestion, d.GraphID, d.Location.Path, d.Location.NodeID} {
			if strings.Contains(carried, whole) {
				t.Errorf("%s carries a long name whole: %.300q", d.Code, carried)
			}
		}
	}
	return codes
}

// Long port, input, output, type and graph names in the rules that the graph of
// TestLongNamesAreShortenedInDiagnostics does not reach.
//
// roadmap: F0.2-AC6
func TestEveryRuleShortensLongNames(t *testing.T) {
	long := strings.Repeat("n", longRunOfNames)
	port := PortDefinition{Type: ValueTypeString, Required: true}
	ports := map[string]PortDefinition{long: port}
	gate := LoopGateDefinition{Config: NodeConfig{"kind": "test_command"}, Inputs: map[string]PortDefinition{long: port, "x" + long: port}}
	definition := &Definition{
		ID: long, Inputs: map[string]InputDefinition{long: {Type: ValueTypeString}}, Edges: []EdgeDefinition{},
		Nodes: map[string]NodeDefinition{
			"looped": {Type: "shell", Outputs: ports, Loop: &LoopDefinition{
				Gate: gate, Baseline: &LoopBaseline{Require: BaselineRequireRed},
				Bindings: []LoopBinding{{From: "candidate.outputs." + long, To: "gate.inputs." + long}},
			}},
			"typed": {Type: long, Config: NodeConfig{"secret_env": map[string]any{"A": "a"}, "policy": map[string]any{}}},
			"ask":   {Type: "human", Config: NodeConfig{"on_reject": "continue", long: "x", "context_inputs": []any{long}}, Outputs: map[string]PortDefinition{"decision": port}},
		},
		GraphInputBindings: []GraphInputBindingDefinition{
			{From: GraphInputReference("inputs." + long), To: NodeInputReference("looped.inputs." + long), Select: "/a"},
		},
		Outputs: map[string]OutputDefinition{long: {From: NodeOutputReference("gone.outputs." + long)}},
	}

	codes := assertShortened(t, Validate(definition).Diagnostics)

	for _, code := range []string{"E_HUMAN_INVALID", "E_HUMAN_REJECT_UNROUTED", "E_LOOP_INVALID", baselineCandidateCode, "E_POLICY_NODE_TYPE", "E_SECRET_ENV_NODE_TYPE", "E_GRAPH_OUTPUT_SOURCE_NODE_NOT_FOUND"} {
		if !codes[code] {
			t.Errorf("the graph no longer raises %s: %v", code, codes)
		}
	}
}

// longBindings is a graph whose node "use" reads two long inputs, one of them
// through a select, and whose graph input and output have long names too.
func longBindings(t *testing.T) (*BindingPlan, string) {
	t.Helper()
	long := strings.Repeat("n", longRunOfNames)
	definition := &Definition{
		SchemaVersion: SchemaVersionV1, ID: long,
		Inputs: map[string]InputDefinition{long: {Type: ValueTypeJSON, Required: true}},
		Nodes: map[string]NodeDefinition{
			"make": {Type: "shell", Outputs: map[string]PortDefinition{long: {Type: ValueTypeJSON}}},
			"use":  {Type: "shell", Inputs: map[string]PortDefinition{long: {Type: ValueTypeString, Required: true}, "m" + long: {Type: ValueTypeString, Required: true}}},
		},
		Edges:              []EdgeDefinition{{From: NodeOutputReference("make.outputs." + long), To: NodeInputReference("use.inputs." + long), Select: "/a"}},
		GraphInputBindings: []GraphInputBindingDefinition{{From: GraphInputReference("inputs." + long), To: NodeInputReference("use.inputs.m" + long), Select: "/a"}},
		Outputs:            map[string]OutputDefinition{long: {From: NodeOutputReference("make.outputs." + long)}},
	}
	plan, result := CompileBindings(definition)
	if plan == nil {
		t.Fatalf("diagnostics = %.2000v", result.Diagnostics)
	}
	return plan, long
}

// An edge without a select hands over the whole value, so its type is checked
// apart from the selected ones.
//
// roadmap: F0.2-AC6
func TestBoundValueTypeMismatchShortensLongNames(t *testing.T) {
	long := strings.Repeat("n", longRunOfNames)
	text := PortDefinition{Type: ValueTypeString}
	plan, result := CompileBindings(&Definition{
		ID: "g", Inputs: map[string]InputDefinition{}, Outputs: map[string]OutputDefinition{},
		Nodes: map[string]NodeDefinition{
			"make": {Type: "shell", Outputs: map[string]PortDefinition{long: text}},
			"use":  {Type: "shell", Inputs: map[string]PortDefinition{long: text}},
		},
		Edges: []EdgeDefinition{{From: NodeOutputReference("make.outputs." + long), To: NodeInputReference("use.inputs." + long)}},
	})
	if plan == nil {
		t.Fatalf("diagnostics = %.2000v", result.Diagnostics)
	}
	_, resolved := plan.ResolveNodeInputs("use", nil, map[string]map[string]Value{"make": {long: NewBooleanValue(true)}})
	if !assertShortened(t, resolved.Diagnostics)["E_BOUND_VALUE_TYPE_MISMATCH"] {
		t.Errorf("diagnostics = %.500v", resolved.Diagnostics)
	}
}

// roadmap: F0.2-AC6
func TestBindingDiagnosticsShortenLongNames(t *testing.T) {
	plan, long := longBindings(t)
	object := func(text string) Value {
		value, err := NewJSONValue([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	resolve := func(graphInput, nodeOutput Value) []Diagnostic {
		_, result := plan.ResolveNodeInputs("use", map[string]Value{long: graphInput}, map[string]map[string]Value{"make": {long: nodeOutput}})
		return result.Diagnostics
	}
	outputs := func(values map[string]map[string]Value) []Diagnostic {
		_, result := plan.ResolveGraphOutputs(values)
		return result.Diagnostics
	}
	missing := func() []Diagnostic {
		_, result := plan.ResolveNodeInputs("use", nil, nil)
		return result.Diagnostics
	}
	unknownNode := func() []Diagnostic {
		_, result := plan.ResolveNodeInputs(long, nil, nil)
		return result.Diagnostics
	}
	for code, diagnostics := range map[string][]Diagnostic{
		"E_GRAPH_INPUT_VALUE_MISSING":        append(plan.ValidateGraphInputs(nil).Diagnostics, missing()...),
		"E_GRAPH_INPUT_VALUE_TYPE_MISMATCH":  plan.ValidateGraphInputs(map[string]Value{long: NewStringValue("")}).Diagnostics,
		"E_GRAPH_INPUT_VALUE_UNKNOWN":        plan.ValidateGraphInputs(map[string]Value{"other": NewStringValue("")}).Diagnostics,
		"E_BOUND_OUTPUT_VALUE_MISSING":       missing(),
		"E_BOUND_VALUE_TYPE_MISMATCH":        resolve(NewStringValue(""), NewStringValue("")),
		"E_BINDING_SELECT_NOT_FOUND":         resolve(object(`{}`), object(`{}`)),
		"E_BINDING_SELECT_TYPE_MISMATCH":     resolve(object(`{"a":1}`), object(`{"a":1}`)),
		"E_GRAPH_OUTPUT_VALUE_MISSING":       outputs(nil),
		"E_GRAPH_OUTPUT_VALUE_TYPE_MISMATCH": outputs(map[string]map[string]Value{"make": {long: NewStringValue("")}}),
		"E_RESOLUTION_NODE_NOT_FOUND":        unknownNode(),
	} {
		if !assertShortened(t, diagnostics)[code] {
			t.Errorf("%s is no longer raised: %.500v", code, diagnostics)
		}
	}
}

// The path of a graph output diagnostic names the field of a short output and
// stops at the collection for a long one.
//
// roadmap: F0.2-AC6
func TestGraphOutputValueDiagnosticPath(t *testing.T) {
	plan, _ := longBindings(t)
	_, result := plan.ResolveGraphOutputs(nil)
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Location.Path != "outputs" {
		t.Fatalf("diagnostics = %.500v", result.Diagnostics)
	}
}

// A node ID over the limit is in no list of independent nodes.
//
// roadmap: F0.2-AC6
func TestIndependentNodesLeaveOutANodeIDOverTheLimit(t *testing.T) {
	long := strings.Repeat("n", MaxNodeIDLength+1)
	got := IndependentNodes(&Definition{Nodes: map[string]NodeDefinition{"a": {}, "b": {}, long: {}}})
	if strings.Join(got["a"], ",") != "b" || strings.Join(got["b"], ",") != "a" || strings.Join(got[long], ",") != "a,b" {
		t.Fatalf("independent = %.500v", got)
	}
}

// Text that failed the grammar is counted and cut in characters, and text that
// is not a reference is one name however many dots it holds.
//
// roadmap: F0.2-AC6
func TestShownNameOfTextOutsideTheGrammar(t *testing.T) {
	atLimit := strings.Repeat("é", MaxNodeIDLength)
	if got := ShownName(atLimit); got != atLimit {
		t.Errorf("128 characters were shortened to %q", got)
	}
	got := ShownName("a" + strings.Repeat("é", MaxNodeIDLength))
	if want := "a" + strings.Repeat("é", 63) + "..."; got != want || !utf8.ValidString(got) {
		t.Errorf("got %q, want %q", got, want)
	}
	dotted := strings.Repeat("ab.", MaxNodeIDLength)
	if got, want := ShownName(dotted), dotted[:64]+"..."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
