package api

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// roadmap: F2.7 FR10
func TestSummarizeGraphDeclaresPortsAndBindingsOfTheDemoGraph(t *testing.T) {
	source, err := os.ReadFile("../../.agents/graphs/demo-vertical.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got := summarizeGraph(source)
	approve := got.Nodes[1]
	if approve.ID != "approve" || !reflect.DeepEqual(approve.Inputs, []GraphPort{{Name: "evidence", Type: "json", Required: true}, {Name: "summary", Type: "string", Required: true}}) || !reflect.DeepEqual(approve.Outputs, []GraphPort{{Name: "decision", Type: "string", Required: true}}) {
		t.Fatalf("approve ports: %+v", approve)
	}
	want := []GraphBinding{
		{Source: BindingSource{Node: "approve", Port: "decision"}, Target: BindingTarget{Node: "apply", Input: "decision"}},
		{Source: BindingSource{Node: "flaky", Port: "json"}, Target: BindingTarget{Node: "approve", Input: "evidence"}},
		{Source: BindingSource{Node: "fast", Port: "stdout"}, Target: BindingTarget{Node: "approve", Input: "summary"}},
	}
	if !reflect.DeepEqual(got.Bindings, want) {
		t.Fatalf("bindings:\n got %+v\nwant %+v", got.Bindings, want)
	}
	if got.Nodes[0].Inputs == nil || len(got.Nodes[2].Inputs) != 0 {
		t.Fatalf("a node without inputs must have an empty, non-nil list: %+v", got.Nodes)
	}
}

func TestSummarizeGraphIncludesGraphInputBindingsAndOptionalPortsInDeterministicOrder(t *testing.T) {
	source := []byte(`schema_version: 0
id: g
inputs:
  topic: {type: string, required: true}
  extra: {type: string, required: false}
nodes:
  b:
    type: shell
    config: {command: /bin/true}
    inputs:
      x: {type: string, required: true}
      opt: {type: string, required: false}
      y: {type: string, required: true}
    outputs: {stdout: {type: string, required: true}}
  a:
    type: shell
    config: {command: /bin/true}
    outputs: {stdout: {type: string, required: true}}
edges:
  - {from: a.outputs.stdout, to: b.inputs.y}
graph_input_bindings:
  - {from: inputs.topic, to: b.inputs.x}
outputs: {}
`)
	first := summarizeGraph(source)
	want := []GraphBinding{
		{Source: BindingSource{Input: "topic"}, Target: BindingTarget{Node: "b", Input: "x"}},
		{Source: BindingSource{Node: "a", Port: "stdout"}, Target: BindingTarget{Node: "b", Input: "y"}},
	}
	if !reflect.DeepEqual(first.Bindings, want) {
		t.Fatalf("bindings: %+v", first.Bindings)
	}
	if got := first.Nodes[1].Inputs[0]; got != (GraphPort{Name: "opt", Type: "string", Required: false}) {
		t.Fatalf("optional input: %+v", got)
	}
	for range 20 {
		again, _ := json.Marshal(summarizeGraph(source))
		want, _ := json.Marshal(first)
		if string(again) != string(want) {
			t.Fatal("summary order is not deterministic")
		}
	}
}

func TestSummarizeGraphOfAnUnparsableGraphHasEmptyCollections(t *testing.T) {
	got := summarizeGraph([]byte("not: [valid"))
	body, _ := json.Marshal(got)
	if string(body) != `{"nodes":[],"edges":[],"bindings":[]}` {
		t.Fatalf("%s", body)
	}
}

func TestGraphSummaryCarriesNoConfiguration(t *testing.T) {
	source := []byte("schema_version: 0\nid: g\ninputs: {}\nnodes:\n  a: {type: shell, config: {command: /bin/echo, args: [TOPSECRET]}, outputs: {stdout: {type: string, required: true}}}\nedges: []\noutputs: {}\n")
	body, _ := json.Marshal(summarizeGraph(source))
	if strings.Contains(string(body), "TOPSECRET") || strings.Contains(string(body), "/bin/echo") {
		t.Fatalf("summary leaks node configuration: %s", body)
	}
}
