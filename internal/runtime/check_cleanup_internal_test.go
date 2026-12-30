package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// A removal that failed in one attempt only does not make two equal failures
// differ (F3.9f requirement 9).
func TestFailedRemovalDoesNotTellTwoFailuresApart(t *testing.T) {
	plain := &events.GateCheckPayload{Reason: "command exited 1"}
	left := &events.GateCheckPayload{Reason: plain.Reason + CheckCleanupNote}
	if redFingerprint(plain) != redFingerprint(left) {
		t.Fatal("the fingerprints differ")
	}
}

// unobserved states that it confines checks, and is not told where to hold
// them. The loop preflight refuses such a runner first; this one does too.
type unobserved struct {
	Executor
	asked *int
}

func (u unobserved) PreflightCheckConfinement(context.Context, CheckAsk) (CheckConfinement, error) {
	*u.asked++
	return CheckConfinement{Root: "/r", Localhost: true}, nil
}

// roadmap: F3.9f-AC4
func TestConfinerThatIsNotObservedCannotConfine(t *testing.T) {
	definition := &graph.Definition{ID: "g", Nodes: map[string]graph.NodeDefinition{"work": {Loop: &graph.LoopDefinition{
		Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{"kind": "test_command", "cwd": "/r", "confinement": graph.ConfinementRequired}},
	}}}}
	asked := 0
	_, err := preflightCheckConfinement(context.Background(), definition, unobserved{asked: &asked}, nil)
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || preflight.Diagnostics.Diagnostics[0].Code != codeConfinementUnavailable || asked != 0 {
		t.Fatalf("err %v, asked %d times", err, asked)
	}
}
