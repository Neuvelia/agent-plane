package yamlgraph_test

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// pinnedDefinition has no limits; its version was recorded before the limits
// fields existed and must never change.
func pinnedDefinition() *graph.Definition {
	return &graph.Definition{
		SchemaVersion: graph.SchemaVersionV0, ID: "pin", Name: "ignored",
		Inputs: map[string]graph.InputDefinition{"x": {Type: graph.ValueTypeString, Required: true}},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Config: graph.NodeConfig{"command": "true"}, Inputs: map[string]graph.PortDefinition{"x": {Type: graph.ValueTypeString, Required: true}}, Outputs: map[string]graph.PortDefinition{"out": {Type: graph.ValueTypeString}}},
		},
		Edges:              []graph.EdgeDefinition{},
		GraphInputBindings: []graph.GraphInputBindingDefinition{{From: "inputs.x", To: "a.inputs.x"}},
		Outputs:            map[string]graph.OutputDefinition{"r": {From: "a.outputs.out"}},
	}
}

// roadmap: F2.3b-AC1, F3.1c-AC1
func TestSemanticVersionUnchangedWhenLimitsAbsent(t *testing.T) {
	got, err := yamlgraph.SemanticVersion(pinnedDefinition())
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256-v0:d292a865e1f48d172b5a551f3275c3fd2742e575d8fec065e02bf2c03fb63126"
	if got != want {
		t.Fatalf("version = %s, want %s", got, want)
	}
}

// pinnedLoopDefinition is a correction loop without tiers; its version was
// recorded on main before loop.tiers existed and must never change.
func pinnedLoopDefinition() *graph.Definition {
	return &graph.Definition{
		SchemaVersion: graph.SchemaVersionV0, ID: "pin-loop",
		Inputs: map[string]graph.InputDefinition{},
		Nodes: map[string]graph.NodeDefinition{"work": {
			Type:    "agent",
			Config:  graph.NodeConfig{"adapter": "codex", "workspace": "/work", "task": "fix", "allowed_paths": []any{"src"}},
			Outputs: map[string]graph.PortDefinition{"raw_metadata": {Type: graph.ValueTypeJSON, Required: true}},
			Loop: &graph.LoopDefinition{
				MaxAttempts: 3,
				Gate: graph.LoopGateDefinition{
					Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
					Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []any{"ok"}, "operator": "eq", "expected": true},
				},
				Bindings: []graph.LoopBinding{{From: "candidate.outputs.raw_metadata", To: "gate.inputs.candidate"}},
			},
		}},
		Edges:   []graph.EdgeDefinition{},
		Outputs: map[string]graph.OutputDefinition{},
	}
}

// roadmap: F1.6b-AC8
// roadmap: F3.8-AC3
func TestSemanticVersionUnchangedWhenLoopTiersAbsent(t *testing.T) {
	got, err := yamlgraph.SemanticVersion(pinnedLoopDefinition())
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256-v0:7a152c021caf2a43c5d89aceca9b472ac5f9c11c2a84178274d5c6c244ebf695"
	if got != want {
		t.Fatalf("version = %s, want %s", got, want)
	}
}

// roadmap: F1.4c-AC5
func TestSemanticVersionChangesOnlyWithADeclaredBaseline(t *testing.T) {
	version := func(d *graph.Definition) string {
		t.Helper()
		got, err := yamlgraph.SemanticVersion(d)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const pinned = "sha256-v0:7a152c021caf2a43c5d89aceca9b472ac5f9c11c2a84178274d5c6c244ebf695"
	if got := version(pinnedLoopDefinition()); got != pinned {
		t.Fatalf("version without baseline = %s, want %s", got, pinned)
	}
	declared := pinnedLoopDefinition()
	declared.Nodes["work"].Loop.Baseline = &graph.LoopBaseline{Require: graph.BaselineRequireRed}
	if version(declared) == pinned {
		t.Fatal("a declared baseline does not change the semantic version")
	}
}

// The version of a loop with a test_command Gate and no confinement was
// recorded with a build of 02f9d46c, before that key existed.
//
// roadmap: F3.9f-AC6
func TestSemanticVersionUnchangedWhenConfinementAbsent(t *testing.T) {
	definition := pinnedLoopDefinition()
	definition.Nodes["work"].Loop.Gate.Config = graph.NodeConfig{"check_id": "tests", "kind": "test_command", "input": "candidate",
		"command": "go", "args": []any{"test", "./..."}, "cwd": "/work", "side_effects": "workspace_writes"}
	got, err := yamlgraph.SemanticVersion(definition)
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256-v0:4aba8ae9b20b85f0a14ef6a83f7e1f6417a45a1aba74116489fc7bf87c10d520"
	if got != want {
		t.Fatalf("version = %s, want %s", got, want)
	}
}
