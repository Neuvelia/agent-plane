package api

import (
	"encoding/json"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// F1.4c: the graph document shows the baseline; a loop without one keeps its shape.
func TestGraphDocumentCarriesLoopBaseline(t *testing.T) {
	for want, baseline := range map[string]*graph.LoopBaseline{
		`{"max_attempts":3,"baseline":{"require":"red"},"gate":{},"bindings":[]}`: {Require: "red"},
		`{"max_attempts":3,"gate":{},"bindings":[]}`:                              nil,
	} {
		def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"work": {Type: "shell", Loop: &graph.LoopDefinition{MaxAttempts: 3, Baseline: baseline}}}}
		got, err := json.Marshal(toDefinitionDTO(def).Nodes["work"].Loop)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("loop = %s, want %s", got, want)
		}
	}
}
