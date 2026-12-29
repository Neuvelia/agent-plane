package edit

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// selectGraph has a json producer whose whole value already feeds a json
// input, a number input and a string input that nothing feeds yet, and a json
// graph input.
const selectGraph = `schema_version: 0
id: select
inputs:
  config: {type: json}
nodes:
  p:
    type: shell
    config: {command: "true", stdout_json: true}
    outputs:
      json: {type: json, required: true}
  c:
    type: shell
    config: {command: "true"}
    inputs:
      whole: {type: json}
      count: {type: number}
      name: {type: string}
edges:
  - {from: p.outputs.json, to: c.inputs.whole}
outputs: {}
`

func strPtr(s string) *string { return &s }

func parsed(t *testing.T, text string) *graph.Definition {
	t.Helper()
	definition, err := yamlgraph.Parse([]byte(text))
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	return definition
}

func TestAddEdgeWithSelectRaisesTheSchemaVersion(t *testing.T) {
	text := mustApply(t, selectGraph, Op{Op: OpAddEdge, From: "p.outputs.json", To: "c.inputs.count", Select: strPtr("/result/count")})
	if !strings.HasPrefix(text, "schema_version: 1\n") || !strings.Contains(text, "  - {from: p.outputs.json, to: c.inputs.count, select: /result/count}\n") {
		t.Fatalf("text:\n%s", text)
	}
	if !graph.Validate(parsed(t, text)).Valid() {
		t.Fatal("the edited graph must be valid")
	}
}

func TestAGraphInputBindingTakesASelect(t *testing.T) {
	text := mustApply(t, selectGraph, Op{Op: OpAddGraphInputBinding, From: "inputs.config", To: "c.inputs.name", Select: strPtr("/name")})
	definition := parsed(t, text)
	if definition.SchemaVersion != graph.SchemaVersionV1 || definition.GraphInputBindings[0].Select != "/name" {
		t.Fatalf("definition = %+v", definition)
	}
}

// roadmap: F2.3b-AC9
func TestSelectPreviewRefusesInvalidChoices(t *testing.T) {
	cases := map[string]struct {
		op   Op
		code string
	}{
		"invalid pointer":                  {Op{Op: OpCanConnect, From: "p.outputs.json", To: "c.inputs.count", Select: strPtr("count")}, "E_BINDING_SELECT_INVALID"},
		"whole json → number":              {Op{Op: OpCanConnect, From: "p.outputs.json", To: "c.inputs.count"}, "E_BINDING_TYPE_MISMATCH"},
		"select from the json graph input": {Op{Op: OpCanConnect, From: "inputs.config", To: "c.inputs.count", Select: strPtr("/n")}, ""},
	}
	for name, c := range cases {
		res, err := Apply([]byte(selectGraph), []Op{c.op})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		q := res.Results[0].Query
		if (c.code == "") != q.OK || q.Code != c.code {
			t.Errorf("%s: query = %+v, want code %q", name, q, c.code)
		}
	}
	res, err := Apply([]byte(selectGraph), []Op{{Op: OpListConnections, From: "p.outputs.json", Select: strPtr("/n")}})
	if err != nil {
		t.Fatal(err)
	}
	verdicts := map[string]bool{}
	for _, option := range res.Results[0].Query.Options {
		verdicts[option.Ref] = option.OK
	}
	if !verdicts["c.inputs.count"] || !verdicts["c.inputs.name"] || verdicts["c.inputs.whole"] {
		t.Fatalf("list_connections with select = %+v", res.Results[0].Query.Options)
	}
}

func TestSetEdgeSelectChangesAndClearsTheSelect(t *testing.T) {
	added := mustApply(t, selectGraph,
		Op{Op: OpAddEdge, From: "p.outputs.json", To: "c.inputs.name", Select: strPtr("/name")},
	)
	changed := mustApply(t, added, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.name", Select: strPtr("/title")})
	if !strings.Contains(changed, "select: /title}") || strings.Contains(changed, "/name") {
		t.Fatalf("changed:\n%s", changed)
	}
	// Clearing would bind a json value to a string input: refused.
	if e := applyErr(t, changed, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.name", Select: strPtr("")}); e.Code != CodeCannotConnect || !strings.Contains(e.Suggestion, "E_BINDING_TYPE_MISMATCH") {
		t.Fatalf("clear = %+v", e)
	}
	// Selecting on the json → json edge and clearing it again round-trips to v0.
	selected := mustApply(t, selectGraph, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.whole", Select: strPtr("/result")})
	if !strings.HasPrefix(selected, "schema_version: 1\n") {
		t.Fatalf("selected:\n%s", selected)
	}
	cleared := mustApply(t, selected, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.whole", Select: strPtr("")})
	if cleared != selectGraph {
		t.Fatalf("clearing the last select must restore the file:\n%s", cleared)
	}
}

func TestSetEdgeSelectRefusesUnknownBindingsAndInvalidPointers(t *testing.T) {
	if e := applyErr(t, selectGraph, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.count", Select: strPtr("/n")}); e.Code != CodeEdgeNotFound {
		t.Fatalf("missing edge = %+v", e)
	}
	if e := applyErr(t, selectGraph, Op{Op: OpSetEdgeSelect, From: "inputs.config", To: "c.inputs.count", Select: strPtr("/n")}); e.Code != CodeBindingNotFound {
		t.Fatalf("missing binding = %+v", e)
	}
	if e := applyErr(t, selectGraph, Op{Op: OpSetEdgeSelect, From: "p.outputs.json", To: "c.inputs.whole", Select: strPtr("/~2")}); e.Code != CodeCannotConnect || !strings.Contains(e.Suggestion, "E_BINDING_SELECT_INVALID") {
		t.Fatalf("invalid pointer = %+v", e)
	}
}

func TestRemovingTheLastSelectingEdgeLowersTheSchemaVersion(t *testing.T) {
	added := mustApply(t, selectGraph, Op{Op: OpAddEdge, From: "p.outputs.json", To: "c.inputs.count", Select: strPtr("/n")})
	removed := mustApply(t, added, Op{Op: OpRemoveEdge, From: "p.outputs.json", To: "c.inputs.count"})
	if removed != selectGraph {
		t.Fatalf("removed:\n%s", removed)
	}
	// A hand-written v1 graph without select keeps its version on other edits.
	v1 := strings.Replace(selectGraph, "schema_version: 0", "schema_version: 1", 1)
	if text := mustApply(t, v1, Op{Op: OpSetName, Name: strPtr("named")}); !strings.HasPrefix(text, "schema_version: 1\n") {
		t.Fatalf("text:\n%s", text)
	}
}

func TestRenamingANodeKeepsTheSelect(t *testing.T) {
	added := mustApply(t, selectGraph, Op{Op: OpAddEdge, From: "p.outputs.json", To: "c.inputs.count", Select: strPtr("/n")})
	renamed := mustApply(t, added, Op{Op: OpRenameNode, ID: "p", NewID: "producer"})
	if !strings.Contains(renamed, "{from: producer.outputs.json, to: c.inputs.count, select: /n}") {
		t.Fatalf("renamed:\n%s", renamed)
	}
}

func TestSelectIsRefusedOnOperationsThatDoNotTakeIt(t *testing.T) {
	if _, err := Decode([]byte(`[{"op": "remove_edge", "from": "a.outputs.o", "to": "b.inputs.i", "select": "/n"}]`)); err == nil {
		t.Fatal("remove_edge must not take select")
	}
	if _, err := Decode([]byte(`[{"op": "set_edge_select", "from": "a.outputs.o", "to": "b.inputs.i"}]`)); err == nil {
		t.Fatal("set_edge_select requires select")
	}
}
