package graph

import (
	"reflect"
	"strings"
	"testing"
)

// baselineDefinition is a Shell loop whose Gate reads the node's own input and
// has an optional candidate input.
func baselineDefinition(change func(*LoopDefinition)) *Definition {
	loop := &LoopDefinition{
		Baseline: &LoopBaseline{Require: BaselineRequireRed},
		Gate: LoopGateDefinition{
			Inputs: map[string]PortDefinition{"task": {Type: ValueTypeString, Required: true}, "candidate": {Type: ValueTypeString}},
			Config: NodeConfig{"check_id": "tests", "kind": gateKindTestCommand},
		},
		Bindings: []LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}, {From: "candidate.outputs.out", To: "gate.inputs.candidate"}},
	}
	change(loop)
	return &Definition{
		ID: "g", Inputs: map[string]InputDefinition{"task": {Type: ValueTypeString, Required: true}}, Edges: []EdgeDefinition{}, Outputs: map[string]OutputDefinition{},
		GraphInputBindings: []GraphInputBindingDefinition{{From: "inputs.task", To: "work.inputs.task"}},
		Nodes: map[string]NodeDefinition{"work": {
			Type: "shell", Config: NodeConfig{},
			Inputs:  map[string]PortDefinition{"task": {Type: ValueTypeString, Required: true}},
			Outputs: map[string]PortDefinition{"out": {Type: ValueTypeString, Required: true}},
			Loop:    loop,
		}},
	}
}

func TestLoopBaselineValidation(t *testing.T) {
	const at = "nodes.work.loop."
	tests := map[string]struct {
		change func(*LoopDefinition)
		want   map[string]string
	}{
		"valid":           {func(*LoopDefinition) {}, map[string]string{}},
		"missing require": {func(l *LoopDefinition) { l.Baseline.Require = "" }, map[string]string{at + "baseline.require": "E_LOOP_INVALID"}},
		"unknown require": {func(l *LoopDefinition) { l.Baseline.Require = "green" }, map[string]string{at + "baseline.require": "E_LOOP_INVALID"}},
		"other gate kind": {func(l *LoopDefinition) { l.Gate.Config["kind"] = "json_predicate" }, map[string]string{at + "baseline": "E_LOOP_INVALID"}},
		"golden patch":    {func(l *LoopDefinition) { l.Baseline.GoldenPatch = "/p.diff" }, map[string]string{at + "baseline.golden_patch": "E_BASELINE_GOLDEN_UNSUPPORTED"}},
		"relative golden": {func(l *LoopDefinition) { l.Baseline.GoldenPatch = "p.diff" }, map[string]string{at + "baseline.golden_patch": "E_BASELINE_GOLDEN_UNSUPPORTED"}},
		"needs a candidate": {func(l *LoopDefinition) {
			l.Gate.Inputs["candidate"] = PortDefinition{Type: ValueTypeString, Required: true}
		}, map[string]string{at + "gate.inputs.candidate": "E_BASELINE_NEEDS_CANDIDATE"}},
		"needs a candidate without baseline": {func(l *LoopDefinition) {
			l.Baseline = nil
			l.Gate.Inputs["candidate"] = PortDefinition{Type: ValueTypeString, Required: true}
		}, map[string]string{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := errorsAt(Validate(baselineDefinition(tt.change))); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("errors = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGoldenPatchRefusalNamesTheFeatureAndHidesThePath(t *testing.T) {
	result := Validate(baselineDefinition(func(l *LoopDefinition) { l.Baseline.GoldenPatch = "/private/fix.diff" }))
	for _, d := range result.Diagnostics {
		if d.Code != "E_BASELINE_GOLDEN_UNSUPPORTED" {
			continue
		}
		if !strings.Contains(d.Message, "not supported yet (F1.4c)") || strings.Contains(d.Message+d.Suggestion, "private") {
			t.Fatalf("diagnostic = %+v", d)
		}
		return
	}
	t.Fatalf("no refusal in %+v", result.Diagnostics)
}

func TestBaselineBindingsLeaveOutTheCandidate(t *testing.T) {
	loop := baselineDefinition(func(*LoopDefinition) {}).Nodes["work"].Loop
	if got, want := loop.BaselineBindings(), []LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %v, want %v", got, want)
	}
}
