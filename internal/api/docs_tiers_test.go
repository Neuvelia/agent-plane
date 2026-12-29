package api

import (
	"encoding/json"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// F1.6b: the graph document shows the tiers, so a client can name every adapter
// a loop may run; a loop without tiers keeps its shape.
func TestGraphDocumentCarriesLoopTiers(t *testing.T) {
	loop := func(tiers []graph.LoopTier) string {
		t.Helper()
		def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"work": {Type: "agent", Loop: &graph.LoopDefinition{MaxAttempts: 3, Tiers: tiers}}}}
		data, err := json.Marshal(toDefinitionDTO(def).Nodes["work"].Loop)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got, want := loop([]graph.LoopTier{{Adapter: "codex", Attempts: 2}, {Adapter: "claude", Attempts: 1}}), `{"max_attempts":3,"tiers":[{"adapter":"codex","attempts":2},{"adapter":"claude","attempts":1}],"gate":{},"bindings":[]}`; got != want {
		t.Errorf("loop = %s, want %s", got, want)
	}
	if got, want := loop(nil), `{"max_attempts":3,"gate":{},"bindings":[]}`; got != want {
		t.Errorf("loop = %s, want %s", got, want)
	}
}
