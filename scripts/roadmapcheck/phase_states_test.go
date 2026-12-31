package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// roadmap: REL2-AC6
func TestRealFeedMatchesExpectedPhaseStates(t *testing.T) {
	registry, phases, err := loadRegistry(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderFeed(registry, phases)
	if err != nil {
		t.Fatal(err)
	}
	var generated feed
	if err := json.Unmarshal(data, &generated); err != nil {
		t.Fatal(err)
	}

	// REL2's independent expectation. Review intentional transitions against
	// the phase exits and P0 items before updating this list.
	want := []phaseState{"done", "done", "now", "next", "later", "later", "later"}
	if len(generated.Phases) != len(want) {
		t.Fatalf("%s has %d phases, want %d", feedPath, len(generated.Phases), len(want))
	}
	for id, state := range want {
		got := generated.Phases[id]
		if got.ID != id || got.State != state {
			t.Errorf("%s phases[%d]: got phase %d %q, want phase %d %q", feedPath, id, got.ID, got.State, id, state)
		}
	}
}
