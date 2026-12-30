package main

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The checks of the composition root add diagnostics of their own; they too
// name a node over the length limit only in short.
//
// roadmap: F0.2-AC6
func TestNodeChecksShortenANodeIDOverTheLimit(t *testing.T) {
	long := strings.Repeat("a", 5*graph.MaxNodeIDLength)
	def := &graph.Definition{
		ID: long, Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Nodes: map[string]graph.NodeDefinition{
			long:       {Type: "shell", Outputs: map[string]graph.PortDefinition{"stdout": {Type: graph.ValueTypeString}}}, // no command: a configuration error
			long + "b": {Type: strings.Repeat("t", 5*graph.MaxNodeIDLength)},
			long + "c": {Type: "shell", Config: graph.NodeConfig{"command": "true"}, Inputs: map[string]graph.PortDefinition{long: {Type: graph.ValueTypeString}}},
			"tiered":   {Type: "agent", Loop: &graph.LoopDefinition{Tiers: []graph.LoopTier{{Adapter: strings.Repeat("t", 5*graph.MaxNodeIDLength), Attempts: 3}}}},
			long + "d": {Type: "agent", Loop: &graph.LoopDefinition{Tiers: []graph.LoopTier{{Adapter: "nope", Attempts: 3}}}},
		},
		Edges: []graph.EdgeDefinition{{From: graph.NodeOutputReference(long + ".outputs.stdout"), To: graph.NodeInputReference(long + "c.inputs." + long)}},
	}

	codes := map[string]bool{}
	for _, d := range validateGraph(def).Diagnostics {
		codes[d.Code] = true
		if d.Code == graph.NodeIDTooLongCode {
			continue
		}
		for _, carried := range []string{d.Message, d.Suggestion, d.GraphID, d.Location.Path, d.Location.NodeID} {
			if strings.Contains(carried, strings.Repeat("a", graph.MaxNodeIDLength+1)) || strings.Contains(carried, strings.Repeat("t", graph.MaxNodeIDLength+1)) {
				t.Errorf("%s carries a long name whole: %.200q", d.Code, carried)
			}
		}
	}
	for _, code := range []string{nodeConfigCode, nodeTypeUnknownCode, edgeInputUnusedCode, tierAdapterCode} {
		if !codes[code] {
			t.Errorf("the graph no longer raises %s: %v", code, codes)
		}
	}
}
