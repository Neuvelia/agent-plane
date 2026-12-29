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
		"golden patch":    {func(l *LoopDefinition) { l.Baseline.GoldenPatch = "/p.diff" }, map[string]string{}},
		"relative golden": {func(l *LoopDefinition) { l.Baseline.GoldenPatch = "p.diff" }, map[string]string{at + "baseline.golden_patch": "E_LOOP_INVALID"}},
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

func TestGoldenPatchMustBeACleanAbsolutePath(t *testing.T) {
	for patch, valid := range map[string]bool{
		"/fixes/a.diff": true, `C:\fixes\a.diff`: true, "C:/fixes/a.diff": true,
		"private/a.diff": false, "/": false, "/private/../a.diff": false, "/private//a.diff": false, "/private/": false,
		"//private/a.diff": false, `\\private\share\a.diff`: false, `C:\private\..\a.diff`: false, `C:\private\a.diff:stream`: false,
		`C:\private\`: false, "C:private.diff": false, "/private\na.diff": false, "/private\x00.diff": false, "/private\xff.diff": false,
	} {
		result := Validate(baselineDefinition(func(l *LoopDefinition) { l.Baseline.GoldenPatch = patch }))
		found := false
		for _, d := range result.Diagnostics {
			if d.Code != "E_LOOP_INVALID" {
				continue
			}
			found = true
			if d.Location.Path != "nodes.work.loop.baseline.golden_patch" || strings.Contains(d.Message+d.Suggestion, "private") {
				t.Errorf("%q: diagnostic = %+v", patch, d)
			}
		}
		if found == valid {
			t.Errorf("%q: refused = %v, want %v", patch, found, !valid)
		}
	}
}

func TestBaselineBindingsLeaveOutTheCandidate(t *testing.T) {
	loop := baselineDefinition(func(*LoopDefinition) {}).Nodes["work"].Loop
	if got, want := loop.BaselineBindings(), []LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %v, want %v", got, want)
	}
}
