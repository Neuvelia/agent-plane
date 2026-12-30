package main

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Messages of the command about inputs and environment names carry long names
// shortened.
//
// roadmap: F0.2-AC6
func TestCommandMessagesShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	def := &graph.Definition{
		ID:     long,
		Inputs: map[string]graph.InputDefinition{long: {Type: graph.ValueTypeNumber}},
		Nodes:  map[string]graph.NodeDefinition{"work": {Type: "agent", Config: graph.NodeConfig{"environment_refs": []any{long}}}},
	}
	_, result, err := parseInputs(def, inputFlags{long + "=x"})
	if err != nil || len(result.Diagnostics) != 1 {
		t.Fatalf("%.300v %.300v", err, result.Diagnostics)
	}
	d := result.Diagnostics[0]
	refused := requireRedactedAgentEnvironment(def, nil, func(string) (string, bool) { return "", true })
	served := refuseUnredactedEnvironment(def, agentStartChecks{lookup: func(string) (string, bool) { return "", true }})
	if refused == nil || served == nil {
		t.Fatal("an unredacted name was accepted")
	}
	for _, carried := range []string{d.Message, d.GraphID, d.Location.Path, refused.Error(), served.Error()} {
		if strings.Contains(carried, strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("carries a long name whole: %.300q", carried)
		}
	}
}

// The refusals of `serve` name an unknown adapter shortened.
//
// roadmap: F0.2-AC6
func TestServedAdapterRefusalsShortenALongAdapterName(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"work": {Type: "agent", Config: graph.NodeConfig{"adapter": long}}}}
	for name, err := range map[string]error{
		"unregistered": refuseUnregisteredAdapters(def, serveAdapters{}),
		"mismatch":     refuseOtherAdapters(def, serveAdapters{}, nil),
	} {
		if err == nil || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("%s: %.600v", name, err)
		}
	}
}
