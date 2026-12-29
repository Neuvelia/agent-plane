package graph

import (
	"maps"
	"slices"
	"testing"
)

func edge(from, to string) EdgeDefinition {
	return EdgeDefinition{From: NodeOutputReference(from + ".outputs.o"), To: NodeInputReference(to + ".inputs.i")}
}

// roadmap: F3.1b-AC5
func TestAncestorsFollowsEdgesTransitivelyAndSkipsSiblings(t *testing.T) {
	// a -> s -> n, b -> n, and a sibling of a that leads elsewhere.
	d := &Definition{Edges: []EdgeDefinition{edge("a", "s"), edge("s", "n"), edge("b", "n"), edge("root", "a"), edge("root", "sibling"), {From: "broken", To: "n.inputs.i"}}}
	got := slices.Sorted(maps.Keys(Ancestors(d, "n")))
	if !slices.Equal(got, []string{"a", "b", "root", "s"}) {
		t.Fatalf("ancestors of n: %v", got)
	}
	if len(Ancestors(d, "root")) != 0 {
		t.Fatal("a root has no ancestors")
	}
}
