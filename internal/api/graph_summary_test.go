package api

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// F2.7 FR10, ADR-0019 amendment: declared ports and bindings of the demo graph.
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
	// A node without inputs or outputs carries [], never null or a missing field.
	body, err := json.Marshal(got.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"id":"apply","type":"shell","inputs":[{"name":"decision","type":"string","required":true}],"outputs":[]}`, `{"id":"fast","type":"shell","inputs":[],"outputs":[{"name":"stdout","type":"string","required":true}]}`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("nodes %s\nlack %s", body, want)
		}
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

// A graph with static units (F1.7) summarizes like any other: units change how a
// node runs, not which ports and bindings it declares.
func TestSummarizeGraphOfAGraphWithUnits(t *testing.T) {
	source := []byte(`schema_version: 0
id: g
units: [work]
inputs:
  topic: {type: string, required: true}
nodes:
  work:
    type: agent
    config: {adapter: codex, task: edit, workspace: ., allowed_paths: ["src/**"]}
    inputs:
      topic: {type: string, required: true}
    outputs:
      raw_metadata: {type: json, required: true}
    loop:
      max_attempts: 2
      gate:
        inputs:
          candidate: {type: json, required: true}
        config: {check_id: c, kind: json_predicate, input: candidate, field: [ok], operator: eq, expected: true}
      bindings:
        - {from: candidate.outputs.raw_metadata, to: gate.inputs.candidate}
edges: []
graph_input_bindings:
  - {from: inputs.topic, to: work.inputs.topic}
outputs: {}
`)
	got := summarizeGraph(source)
	if len(got.Nodes) != 1 || got.Nodes[0].MaxAttempts != 2 || !reflect.DeepEqual(got.Nodes[0].Outputs, []GraphPort{{Name: "raw_metadata", Type: "json", Required: true}}) {
		t.Fatalf("nodes: %+v", got.Nodes)
	}
	// Loop-internal bindings (candidate -> gate) are not graph bindings.
	if want := []GraphBinding{{Source: BindingSource{Input: "topic"}, Target: BindingTarget{Node: "work", Input: "topic"}}}; !reflect.DeepEqual(got.Bindings, want) {
		t.Fatalf("bindings: %+v", got.Bindings)
	}
}
