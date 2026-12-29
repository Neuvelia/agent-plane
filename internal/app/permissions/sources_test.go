package permissions

import (
	"maps"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func TestSourcesNameTheNodeTheGraphDefaultOrNothing(t *testing.T) {
	definition := &graph.Definition{
		Policy: graph.PolicyConfig{"defaults": map[string]any{"network": "off", "shell": "on"}},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Config: map[string]any{"policy": map[string]any{"shell": "off", "commands": []any{}}}},
			"h": {Type: "human"},
		},
	}
	sources, err := Sources(definition)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"paths_write": SourceNotDeclared, "network": SourceGraphDefault, "shell": SourceNode, "commands": SourceNode}
	if len(sources) != 1 || !maps.Equal(sources["a"], want) {
		t.Fatalf("sources = %v", sources)
	}
}
