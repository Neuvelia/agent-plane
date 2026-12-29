package runtime

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The event contract keeps its own copy of the pointer limit because events
// imports nothing from graph. The runtime records every pointer the graph
// accepts, so the two limits must stay equal: a longer graph limit would make
// appendEvent reject a valid selected value (F2.3b, ADR-0040 decision 7).
func TestSelectedValueLimitEqualsTheGraphPointerLimit(t *testing.T) {
	if events.MaxSelectBytes != graph.MaxPointerBytes {
		t.Fatalf("events.MaxSelectBytes = %d, graph.MaxPointerBytes = %d", events.MaxSelectBytes, graph.MaxPointerBytes)
	}
}
