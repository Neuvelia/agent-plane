package graph

import (
	"reflect"
	"testing"
)

func sourcesPlan(t *testing.T) *BindingPlan {
	t.Helper()
	text := func(required bool) PortDefinition { return PortDefinition{Type: ValueTypeString, Required: required} }
	plan, result := CompileBindings(&Definition{
		ID:     "sources",
		Name:   "Sources",
		Inputs: map[string]InputDefinition{"goal": {Type: ValueTypeString, Required: true}, "hint": {Type: ValueTypeString}, "tone": {Type: ValueTypeString}},
		Nodes: map[string]NodeDefinition{
			"make": {Type: "shell", Outputs: map[string]PortDefinition{"out": text(true)}},
			"use": {
				Type:    "shell",
				Inputs:  map[string]PortDefinition{"a": text(true), "b": text(true), "goal": text(false), "hint": text(false), "tone": text(false), "tone_again": text(true)},
				Outputs: map[string]PortDefinition{"out": text(true)},
			},
		},
		Edges: []EdgeDefinition{{From: "make.outputs.out", To: "use.inputs.b"}, {From: "make.outputs.out", To: "use.inputs.a"}},
		GraphInputBindings: []GraphInputBindingDefinition{
			{From: "inputs.tone", To: "use.inputs.tone"}, {From: "inputs.tone", To: "use.inputs.tone_again"},
			{From: "inputs.hint", To: "use.inputs.hint"}, {From: "inputs.goal", To: "use.inputs.goal"},
		},
		Outputs: map[string]OutputDefinition{"y": {From: "use.outputs.out"}, "x": {From: "make.outputs.out"}, "z": {From: "use.outputs.out"}},
	})
	if !result.Valid() {
		t.Fatalf("compile: %+v", result.Diagnostics)
	}
	return plan
}

func TestReadSourcesAreSortedDistinctAndMarkOptionalGraphInputs(t *testing.T) {
	got, err := sourcesPlan(t).ReadSources([]string{"use"})
	if err != nil {
		t.Fatal(err)
	}
	want := []ValueSource{
		{Port: "goal", Required: true}, {Port: "hint"}, {Port: "tone", Required: true},
		{NodeID: "make", Port: "out", Required: true}, {NodeID: "use", Port: "out", Required: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %+v, want %+v", got, want)
	}
}

func TestReadSourcesWithoutNodesAreTheGraphOutputs(t *testing.T) {
	got, err := sourcesPlan(t).ReadSources(nil)
	want := []ValueSource{{NodeID: "make", Port: "out", Required: true}, {NodeID: "use", Port: "out", Required: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %+v, %v, want %+v", got, err, want)
	}
}

func TestReadSourcesRejectsAnUnknownNodeAndANilPlan(t *testing.T) {
	if _, err := sourcesPlan(t).ReadSources([]string{"absent"}); err == nil {
		t.Fatal("unknown node accepted")
	}
	var none *BindingPlan
	if _, err := none.ReadSources(nil); err == nil {
		t.Fatal("nil plan accepted")
	}
}
