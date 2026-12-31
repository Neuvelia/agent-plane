package edit

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// pastedSecret stands for text typed or pasted where an id or a name belongs.
// It fails the identifier grammar, as a credential usually does; secretMark is
// the part no message may hold.
const (
	pastedSecret = "TOKEN=sk_Live9f3Q"
	secretMark   = "sk_Live9f3Q"
)

// authorTextGraph is a valid graph for the operations below.
const authorTextGraph = `schema_version: 0
id: g
inputs:
  topic: {type: string}
nodes:
  a:
    type: shell
    config: {command: "true", env: plain}
    inputs: {in: {type: string}}
    outputs: {out: {type: string}, count: {type: number}}
    loop:
      gate:
        inputs: {seen: {type: string}}
        config: {check_id: c, kind: json_predicate}
      bindings:
        - {from: candidate.outputs.out, to: gate.inputs.seen}
  b:
    type: shell
    config: {command: "true"}
    inputs: {text: {type: string}}
edges: []
graph_input_bindings: []
outputs: {}
`

// invalidNamesGraph already holds names outside the grammar, which the parser
// accepts and only the validator reports.
var invalidNamesGraph = strings.ReplaceAll(`schema_version: 0
id: g
inputs:
  "SECRET": {type: string}
nodes:
  "SECRET":
    type: shell
    config: {command: "true", "SECRET": plain}
    inputs: {"SECRET": {type: string}}
    outputs: {"SECRET": {type: string}, count: {type: "SECRET"}}
  "null-SECRET": null
  typed:
    type: "SECRET"
  a:
    type: shell
    config: {command: "true"}
    outputs: {out: {type: string}, "SECRET": {type: string}, odd: {type: "SECRET"}}
    loop:
      gate:
        inputs: {seen: {type: string}, "SECRET": {type: string}, odd: {type: "SECRET"}}
        config: {check_id: c, kind: json_predicate}
      bindings:
        - {from: candidate.outputs.out, to: "gate.inputs.SECRET"}
edges: []
outputs: {}
`, "SECRET", pastedSecret)

func gateWith(port, portType string) *LoopGate {
	return &LoopGate{Inputs: map[string]PortSpec{port: {Type: portType}}, Config: json.RawMessage(`{"check_id":"c","kind":"json_predicate"}`)}
}

// refusal is one operation that must be refused, with the code it keeps.
type refusal struct {
	name string
	op   Op
	code string
}

// requestRefusals sends the secret as every id, name, type, reference and path
// key an operation takes.
func requestRefusals() []refusal {
	s := pastedSecret
	str := json.RawMessage(`"x"`)
	return []refusal{
		{"unknown operation", Op{Op: s}, CodeUnknownOp},
		{"add_node id", Op{Op: OpAddNode, ID: s, Type: "shell"}, CodeNodeID},
		{"add_node type", Op{Op: OpAddNode, ID: "n", Type: s}, CodeNodeType},
		{"remove_node", Op{Op: OpRemoveNode, ID: s}, CodeNodeNotFound},
		{"rename_node id", Op{Op: OpRenameNode, ID: s, NewID: "n"}, CodeNodeNotFound},
		{"rename_node new_id", Op{Op: OpRenameNode, ID: "a", NewID: s}, CodeNodeID},
		{"set_layout", Op{Op: OpSetLayout, Nodes: map[string]Position{s: {}}}, CodeNodeNotFound},
		{"add_edge from", Op{Op: OpAddEdge, From: s, To: "b.inputs.text"}, CodeCannotConnect},
		{"add_edge to", Op{Op: OpAddEdge, From: "a.outputs.out", To: s}, CodeCannotConnect},
		{"add_edge port", Op{Op: OpAddEdge, From: "a.outputs." + s, To: "b.inputs.text"}, CodeCannotConnect},
		{"add_edge select", Op{Op: OpAddEdge, From: "a.outputs.out", To: "b.inputs.text", Select: &s}, CodeCannotConnect},
		{"remove_edge", Op{Op: OpRemoveEdge, From: s, To: s}, CodeEdgeNotFound},
		{"set_edge_select edge", Op{Op: OpSetEdgeSelect, From: s, To: s, Select: ptr("/x")}, CodeEdgeNotFound},
		{"set_edge_select binding", Op{Op: OpSetEdgeSelect, From: "inputs.topic", To: s, Select: ptr("/x")}, CodeBindingNotFound},
		{"set_config node", Op{Op: OpSetConfig, Node: s, Path: []string{"command"}, Value: str}, CodeNodeNotFound},
		{"set_config path", Op{Op: OpSetConfig, Node: "a", Path: []string{"env", s}, Value: str}, CodeConfigPath},
		{"set_config repeated key", Op{Op: OpSetConfig, Node: "a", Path: []string{"env"}, Value: json.RawMessage(`{"` + s + `":1,"` + s + `":2}`)}, CodeValue},
		{"set_config number", Op{Op: OpSetConfig, Node: "a", Path: []string{"env"}, Value: json.RawMessage(`1e999`)}, CodeValue},
		{"set_config secret_env", Op{Op: OpSetConfig, Node: s, Path: []string{secretEnvKey, s}, Value: str}, CodeSecretsReadOnly},
		{"unset_config node", Op{Op: OpUnsetConfig, Node: s, Path: []string{"command"}}, CodeNodeNotFound},
		{"set_loop_config node", Op{Op: OpSetLoopConfig, Node: s, Path: []string{"kind"}, Value: str}, CodeNodeNotFound},
		{"set_loop_config path", Op{Op: OpSetLoopConfig, Node: "a", Path: []string{"kind", s}, Value: str}, CodeConfigPath},
		{"unset_loop_config secret_env", Op{Op: OpUnsetLoopConfig, Node: "a", Path: []string{secretEnvKey, s}}, CodeSecretsReadOnly},
		{"add_port node", Op{Op: OpAddPort, Node: s, Direction: DirectionInput, Port: "p", Type: "string"}, CodeNodeNotFound},
		{"add_port port", Op{Op: OpAddPort, Node: "a", Direction: DirectionInput, Port: s, Type: "string"}, CodePortInvalid},
		{"add_port type", Op{Op: OpAddPort, Node: "a", Direction: DirectionInput, Port: "p", Type: s}, CodePortInvalid},
		{"update_port port", Op{Op: OpUpdatePort, Node: "a", Direction: DirectionInput, Port: s, Type: "json"}, CodePortNotFound},
		{"update_port type", Op{Op: OpUpdatePort, Node: "a", Direction: DirectionInput, Port: "in", Type: s}, CodePortInvalid},
		{"update_port new_port", Op{Op: OpUpdatePort, Node: "a", Direction: DirectionInput, Port: "in", NewPort: s}, CodePortInvalid},
		{"remove_port", Op{Op: OpRemovePort, Node: "a", Direction: DirectionOutput, Port: s}, CodePortNotFound},
		{"set_loop node", Op{Op: OpSetLoop, Node: s, Gate: gateWith("g", "string")}, CodeNodeNotFound},
		{"set_loop gate input", Op{Op: OpSetLoop, Node: "a", Gate: gateWith(s, "string")}, CodeLoopInvalid},
		{"set_loop binding from", Op{Op: OpSetLoop, Node: "a", Gate: gateWith("g", "string"), Bindings: []LoopBinding{{From: s, To: "gate.inputs.g"}}}, CodeLoopInvalid},
		{"set_loop binding to", Op{Op: OpSetLoop, Node: "a", Gate: gateWith("g", "string"), Bindings: []LoopBinding{{From: "candidate.outputs.out", To: s}}}, CodeLoopInvalid},
		{"set_loop secret_env", Op{Op: OpSetLoop, Node: s, Gate: &LoopGate{Config: json.RawMessage(`{"secret_env":{}}`)}}, CodeSecretsReadOnly},
		{"clear_loop", Op{Op: OpClearLoop, Node: s}, CodeNodeNotFound},
		{"set_loop_attempts", Op{Op: OpSetLoopAttempts, Node: s}, CodeNodeNotFound},
		{"set_loop_gate_input port", Op{Op: OpSetLoopGateInput, Node: "a", Port: s, Type: "string"}, CodeLoopInvalid},
		{"remove_loop_gate_input port", Op{Op: OpRemoveLoopGateInput, Node: "a", Port: s}, CodePortNotFound},
		{"set_loop_bindings", Op{Op: OpSetLoopBindings, Node: "a", Bindings: []LoopBinding{{From: "candidate.outputs." + s, To: "gate.inputs.seen"}}}, CodeLoopInvalid},
		{"set_units", Op{Op: OpSetUnits, Units: []string{s}}, CodeUnitsInvalid},
		{"add_graph_input id", Op{Op: OpAddGraphInput, ID: s, Type: "string"}, CodePortInvalid},
		{"add_graph_input type", Op{Op: OpAddGraphInput, ID: "i", Type: s}, CodePortInvalid},
		{"update_graph_input id", Op{Op: OpUpdateGraphInput, ID: s, Type: "json"}, CodeGraphInputNotFound},
		{"update_graph_input type", Op{Op: OpUpdateGraphInput, ID: "topic", Type: s}, CodePortInvalid},
		{"update_graph_input new_id", Op{Op: OpUpdateGraphInput, ID: "topic", NewID: s}, CodePortInvalid},
		{"remove_graph_input", Op{Op: OpRemoveGraphInput, ID: s}, CodeGraphInputNotFound},
		{"add_graph_input_binding from", Op{Op: OpAddGraphInputBinding, From: s, To: "b.inputs.text"}, CodeCannotConnect},
		{"add_graph_input_binding to", Op{Op: OpAddGraphInputBinding, From: "inputs.topic", To: s}, CodeCannotConnect},
		{"remove_graph_input_binding", Op{Op: OpRemoveGraphInputBinding, From: s, To: s}, CodeBindingNotFound},
		{"set_graph_output id", Op{Op: OpSetGraphOutput, ID: s, From: "a.outputs.out"}, CodeGraphOutputInvalid},
		{"set_graph_output from", Op{Op: OpSetGraphOutput, ID: "o", From: s}, CodeGraphOutputInvalid},
		{"remove_graph_output", Op{Op: OpRemoveGraphOutput, ID: s}, CodeGraphOutputInvalid},
	}
}

// fileRefusals name things the file itself holds under an invalid name.
func fileRefusals() []refusal {
	s := pastedSecret
	str := json.RawMessage(`"x"`)
	return []refusal{
		{"set_config below a scalar", Op{Op: OpSetConfig, Node: s, Path: []string{s, "k"}, Value: str}, CodeConfigPath},
		{"set_config on a null node", Op{Op: OpSetConfig, Node: "null-" + s, Path: []string{"k"}, Value: str}, CodeParse},
		{"set_loop_config without a loop", Op{Op: OpSetLoopConfig, Node: s, Path: []string{"k"}, Value: str}, CodeLoopInvalid},
		{"set_loop_attempts without a loop", Op{Op: OpSetLoopAttempts, Node: s}, CodeLoopInvalid},
		{"set_loop on another type", Op{Op: OpSetLoop, Node: "typed", Gate: gateWith("g", "string")}, CodeLoopInvalid},
		{"set_units twice", Op{Op: OpSetUnits, Units: []string{s, s}}, CodeUnitsInvalid},
		{"set_loop_bindings types", Op{Op: OpSetLoopBindings, Node: "a", Bindings: []LoopBinding{{From: "candidate.outputs.odd", To: "gate.inputs." + s}}}, CodeLoopInvalid},
		{"set_loop_bindings reference and target type", Op{Op: OpSetLoopBindings, Node: "a", Bindings: []LoopBinding{{From: "candidate.outputs." + s, To: "gate.inputs.odd"}}}, CodeLoopInvalid},
		{"set_loop_bindings twice", Op{Op: OpSetLoopBindings, Node: "a", Bindings: []LoopBinding{
			{From: "candidate.outputs." + s, To: "gate.inputs." + s}, {From: "candidate.outputs.out", To: "gate.inputs." + s},
		}}, CodeLoopInvalid},
		{"remove_loop_gate_input bound", Op{Op: OpRemoveLoopGateInput, Node: "a", Port: s}, CodeLoopInvalid},
	}
}

// Node, Edge and Path address the element for the client and keep what the
// operation named; everything written for a reader is checked.
func assertNoSecretInText(t *testing.T, e *Error) {
	t.Helper()
	for _, text := range append([]string{e.Error(), e.Message, e.Suggestion}, e.Reasons...) {
		if strings.Contains(text, secretMark) {
			t.Errorf("error quotes text outside the grammar: %q", text)
		}
	}
}

// F3.8 acceptance criterion 18, for edit operations (issue #721).
func TestRefusedOperationsNeverQuoteTextOutsideTheGrammar(t *testing.T) {
	for source, c := range map[string]struct {
		text     string
		refusals []refusal
	}{
		"request": {authorTextGraph, requestRefusals()},
		"file":    {invalidNamesGraph, fileRefusals()},
	} {
		for _, r := range c.refusals {
			t.Run(source+"/"+r.name, func(t *testing.T) {
				e := applyErr(t, c.text, r.op)
				if e.Code != r.code {
					t.Errorf("code %s (%s), want %s", e.Code, e.Message, r.code)
				}
				assertNoSecretInText(t, e)
			})
		}
	}
}

// An operation added later must join the tables above.
func TestEveryOperationIsCheckedForQuotedText(t *testing.T) {
	covered := map[string]bool{
		OpCanConnect: true, OpListConnections: true, // TestQueryAnswersNeverQuoteTextOutsideTheGrammar
		OpSetName: true, // takes free text and refuses none
	}
	for _, r := range append(requestRefusals(), fileRefusals()...) {
		covered[r.op.Op] = true
	}
	for _, name := range opNames {
		if !covered[name] {
			t.Errorf("no case sends a secret-like value through %s", name)
		}
	}
}

func TestQueryAnswersNeverQuoteTextOutsideTheGrammar(t *testing.T) {
	for name, op := range map[string]Op{
		"can_connect from":        {Op: OpCanConnect, From: pastedSecret, To: "b.inputs.text"},
		"can_connect to":          {Op: OpCanConnect, From: "a.outputs.out", To: pastedSecret},
		"can_connect graph input": {Op: OpCanConnect, From: "inputs." + pastedSecret, To: "b.inputs.text"},
		"list_connections from":   {Op: OpListConnections, From: "a.outputs." + pastedSecret},
		"list_connections to":     {Op: OpListConnections, To: pastedSecret},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := Apply([]byte(authorTextGraph), []Op{op})
			if err != nil {
				t.Fatal(err)
			}
			q := res.Results[0].Query
			if q.OK || q.Code != CodeInvalidOp || strings.Contains(q.Message, secretMark) {
				t.Errorf("answer = %+v", q)
			}
		})
	}
}

func TestDecodeErrorsNeverQuoteTextOutsideTheGrammar(t *testing.T) {
	for name, c := range map[string]struct{ body, code string }{
		"unknown field":                {`[{"op":"add_node","` + pastedSecret + `":1}]`, CodeInvalidOp},
		"unknown operation":            {`[{"op":"` + pastedSecret + `"}]`, CodeUnknownOp},
		"unknown operation, select":    {`[{"op":"` + pastedSecret + `","select":"/x"}]`, CodeInvalidOp},
		"wrong type below a node id":   {`[{"op":"set_layout","nodes":{"` + pastedSecret + `":{"x":"` + pastedSecret + `"}}}]`, CodeInvalidOp},
		"number that does not fit":     {`[{"op":"set_loop_attempts","node":"a","max_attempts":4111111111111111.5}]`, CodeInvalidOp},
		"text that is not JSON at all": {pastedSecret, CodeInvalidOp},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode([]byte(c.body))
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("error = %v, want *Error", err)
			}
			if e.Code != c.code || strings.Contains(e.Message, "4111111111111111") {
				t.Errorf("%s: %s", e.Code, e.Message)
			}
			assertNoSecretInText(t, e)
		})
	}
}

// Text in the grammar is still quoted, text outside it is replaced, and the
// fields that address the element do not change.
func TestRefusalsNameWhatMatchesTheGrammarAndKeepTheirPaths(t *testing.T) {
	placeholder := graph.InvalidIdentifierText
	for name, c := range map[string]struct {
		op   Op
		want Error
	}{
		"valid node id": {Op{Op: OpRemoveNode, ID: "ghost"},
			Error{Message: `node "ghost" does not exist`, Node: "ghost"}},
		"invalid node id": {Op{Op: OpRemoveNode, ID: pastedSecret},
			Error{Message: "node " + placeholder + " does not exist", Node: pastedSecret}},
		"edge with one valid end": {Op{Op: OpRemoveEdge, From: "a.outputs.out", To: pastedSecret},
			Error{Message: "there is no edge a.outputs.out -> " + placeholder, Edge: "a.outputs.out -> " + pastedSecret}},
		"reference of the wrong kind": {Op{Op: OpSetGraphOutput, ID: "o", From: "a.inputs.in"},
			Error{Message: `"a.inputs.in" is not a node output reference (NODE.outputs.PORT)`, Path: "outputs.o"}},
		"config path": {Op{Op: OpSetConfig, Node: "a", Path: []string{secretEnvKey, pastedSecret}, Value: json.RawMessage(`"x"`)},
			Error{Message: "secret declarations and bindings are read-only in the editor; nodes.a.config.secret_env." + placeholder + " cannot be changed here",
				Node: "a", Path: "nodes.a.config.secret_env." + pastedSecret}},
	} {
		t.Run(name, func(t *testing.T) {
			e := applyErr(t, authorTextGraph, c.op)
			if e.Message != c.want.Message || e.Node != c.want.Node || e.Edge != c.want.Edge || e.Path != c.want.Path {
				t.Errorf("got %+v\nwant %+v", *e, c.want)
			}
		})
	}
}
