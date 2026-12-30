package gate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Gate errors carry a long name from the graph shortened.
//
// roadmap: F0.2-AC6
func TestConfigErrorsShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	cwd := t.TempDir()
	port := graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	inputs := map[string]graph.PortDefinition{"candidate": port}
	testCommand := func(extra graph.NodeConfig) graph.NodeConfig {
		config := graph.NodeConfig{"kind": "test_command", "check_id": "c", "command": "true", "cwd": cwd, "side_effects": "none", "input": "candidate"}
		for key, value := range extra {
			config[key] = value
		}
		return config
	}
	for name, config := range map[string]graph.NodeConfig{
		"kind":               {"kind": long, "check_id": "c"},
		"unknown field":      {"kind": "command", "check_id": "c", long: 1},
		"command input":      {"kind": "command", "check_id": "c", "command": diffCommand, "cwd": cwd, "left_input": long, "right_input": long},
		"scope input":        {"kind": "changed_files_scope", "check_id": "c", "mode": "deny", "workspace": cwd, "allowed_paths": []any{"a"}, "input": long},
		"test_command input": testCommand(graph.NodeConfig{"input": long}),
		"env NUL":            testCommand(graph.NodeConfig{"env": map[string]any{long: "\x00"}}),
		"env name":           testCommand(graph.NodeConfig{"env_allowlist": []any{long + "="}}),
	} {
		err := (Executor{}).ValidateNodeConfig("check", graph.NodeDefinition{Type: "gate", Config: config, Inputs: inputs})
		if err == nil || !strings.Contains(err.Error(), "nnn...") || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("%s: %.300v", name, err)
		}
	}
}

// roadmap: F0.2-AC6
func TestRunErrorsShortenLongInputNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	cwd := filepath.Clean(t.TempDir())
	port := func(kind graph.ValueType) graph.PortDefinition {
		return graph.PortDefinition{Type: kind, Required: true}
	}
	text := map[string]graph.PortDefinition{long: port(graph.ValueTypeString), "r" + long: port(graph.ValueTypeString)}
	diff := graph.NodeConfig{"kind": "command", "check_id": "c", "command": diffCommand, "cwd": cwd, "left_input": long, "right_input": "r" + long}
	for name, c := range map[string]struct {
		node   graph.NodeDefinition
		values map[string]graph.Value
	}{
		"left":  {graph.NodeDefinition{Type: "gate", Config: diff, Inputs: text}, nil},
		"right": {graph.NodeDefinition{Type: "gate", Config: diff, Inputs: text}, map[string]graph.Value{long: graph.NewStringValue(cwd)}},
		"json": {graph.NodeDefinition{Type: "gate", Inputs: map[string]graph.PortDefinition{long: port(graph.ValueTypeJSON)},
			Config: graph.NodeConfig{"kind": "json_predicate", "check_id": "c", "input": long, "field": []any{"a"}, "operator": "eq", "expected": true}}, nil},
		"candidate": {graph.NodeDefinition{Type: "gate", Inputs: map[string]graph.PortDefinition{long: port(graph.ValueTypeString)},
			Config: graph.NodeConfig{"kind": "changed_files_scope", "check_id": "c", "mode": "deny", "workspace": cwd, "allowed_paths": []any{"a"}, "input": long}}, nil},
	} {
		_, err := (Executor{}).ExecuteNode(context.Background(), "check", c.node, c.values)
		if err == nil || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("%s: %.300v", name, err)
		}
	}
}
