package runtime

import (
	"context"
	"strings"
	"testing"
)

// A view that lacks one of its upstream units would run its node on other
// files, so none is built.
//
// roadmap: F3.1b-AC11
func TestNoViewIsBuiltWhileAnUpstreamUnitIsNotIntegrated(t *testing.T) {
	m := &runMachine{
		isolation:  isolationPlan{views: map[string]map[string]bool{"n": {"a": true, "b": true}}},
		integrated: []integratedUnit{{nodeID: "a"}},
	}
	_, err := m.buildView(context.Background(), "n")
	if err == nil || !strings.Contains(err.Error(), "not every upstream unit is integrated") {
		t.Fatalf("err = %v", err)
	}
}
