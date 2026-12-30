package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Agent errors carry a long name from the graph shortened.
//
// roadmap: F0.2-AC6
func TestErrorsShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	node := func(config graph.NodeConfig, outputs map[string]graph.PortDefinition) graph.NodeDefinition {
		base := graph.NodeConfig{"adapter": "codex", "workspace": t.TempDir(), "task": "x"}
		for key, value := range config {
			base[key] = value
		}
		return graph.NodeDefinition{Type: "agent", Config: base, Outputs: outputs}
	}
	for name, definition := range map[string]graph.NodeDefinition{
		"config field": node(graph.NodeConfig{long: 1}, nil),
		"output":       node(nil, map[string]graph.PortDefinition{long: {Type: graph.ValueTypeString}}),
	} {
		err := (Executor{}).ValidateNodeConfig("work", definition)
		if err == nil || !strings.Contains(err.Error(), "nnn...") || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
			t.Errorf("%s: %.300v", name, err)
		}
	}
	bare := (&ExecutionError{NodeID: "work", AdapterID: AdapterID(long), Kind: ErrorUnavailable}).Error()
	if strings.Contains(bare, strings.Repeat("n", graph.MaxNodeIDLength+1)) {
		t.Errorf("error without a cause: %.600s", bare)
	}
	_, err := (Executor{}).ExecuteNode(context.Background(), "work", node(graph.NodeConfig{"adapter": long}, nil), nil)
	if err == nil || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
		t.Errorf("unregistered adapter: %.600v", err)
	}
}
