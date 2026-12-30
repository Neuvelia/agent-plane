package shell

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Shell errors carry a long name from the graph shortened.
//
// roadmap: F0.2-AC6
func TestErrorsShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	text := graph.PortDefinition{Type: graph.ValueTypeString}
	for name, node := range map[string]graph.NodeDefinition{
		"config field": {Config: graph.NodeConfig{"command": "true", long: 1}},
		"output":       {Config: graph.NodeConfig{"command": "true"}, Outputs: map[string]graph.PortDefinition{long: text}},
		"env value":    {Config: graph.NodeConfig{"command": "true", "input_env": map[string]any{long: 1}}},
		"input_env":    {Config: graph.NodeConfig{"command": "true", "input_env": map[string]any{long: "A"}}},
	} {
		node.Type = "shell"
		_, err := (Executor{}).ExecuteNode(context.Background(), "work", node, nil)
		if err == nil || !strings.Contains(err.Error(), "nnn...") || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("%s: %.300v", name, err)
		}
	}
}
