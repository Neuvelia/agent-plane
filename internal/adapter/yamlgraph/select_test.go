package yamlgraph_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const selectingGraph = `schema_version: 1
id: select
inputs:
  config: {type: json, required: true}
nodes:
  p:
    type: shell
    config: {command: /usr/bin/true}
    outputs:
      report: {type: json, required: true}
  c:
    type: shell
    config: {command: /usr/bin/true}
    inputs:
      count: {type: number, required: true}
      name: {type: string, required: true}
edges:
  - {from: p.outputs.report, to: c.inputs.count, select: /result/count}
graph_input_bindings:
  - {from: inputs.config, to: c.inputs.name, select: /name}
outputs: {}
`

func TestSchemaV1SelectRoundTrips(t *testing.T) {
	definition, err := yamlgraph.Parse([]byte(selectingGraph))
	if err != nil {
		t.Fatal(err)
	}
	if definition.SchemaVersion != graph.SchemaVersionV1 || definition.Edges[0].Select != "/result/count" || definition.GraphInputBindings[0].Select != "/name" {
		t.Fatalf("parsed = %+v", definition)
	}
	encoded, err := yamlgraph.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	again, err := yamlgraph.Parse(encoded)
	if err != nil || !reflect.DeepEqual(again, definition) {
		t.Fatalf("round trip = %+v, %v", again, err)
	}
	if !graph.Validate(definition).Valid() {
		t.Fatalf("diagnostics = %+v", graph.Validate(definition).Diagnostics)
	}
}

func TestAnEdgeWithoutSelectIsWrittenWithoutTheField(t *testing.T) {
	encoded, err := yamlgraph.Marshal(pinnedDefinition())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "select") {
		t.Fatalf("a v0 graph must not gain a select field:\n%s", encoded)
	}
}

// roadmap: F2.3b-AC8
func TestChangingSelectChangesTheSemanticVersion(t *testing.T) {
	definition, err := yamlgraph.Parse([]byte(selectingGraph))
	if err != nil {
		t.Fatal(err)
	}
	first, err := yamlgraph.SemanticVersion(definition)
	if err != nil {
		t.Fatal(err)
	}
	definition.Edges[0].Select = "/result/total"
	second, _ := yamlgraph.SemanticVersion(definition)
	definition.Edges[0].Select = "/result/count"
	definition.GraphInputBindings[0].Select = "/title"
	third, _ := yamlgraph.SemanticVersion(definition)
	if first == second || first == third || second == third {
		t.Fatalf("versions must differ: %s %s %s", first, second, third)
	}
}
