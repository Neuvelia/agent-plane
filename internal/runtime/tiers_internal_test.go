package runtime

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func redWithPath(path string) *events.GateCheckPayload {
	return &events.GateCheckPayload{Verdict: events.CheckRed, Evidence: []events.GateEvidence{{Path: path}}}
}

// The secret scan runs in the worker, before the coordinator decides on a
// retry, so both must agree on every attempt and the worker must not move the
// ladder. A granted node cannot have tiers yet (Agent secret_env is rejected),
// so this is proven on the decision itself.
func TestWorkerForecastsTheCoordinatorsRetryDecision(t *testing.T) {
	tiers := []graph.LoopTier{{Adapter: "cheap", Attempts: 2}, {Adapter: "strong", Attempts: 3}}
	for name, test := range map[string]struct {
		tiers    []graph.LoopTier
		evidence []string // one red per attempt; the last ends the loop
	}{
		"no tiers ignores repetition": {nil, []string{"a", "a", "a", "a", "a"}},
		"tiers use the whole budget":  {tiers, []string{"a", "b", "c", "d", "e"}},
		"last tier ends early":        {tiers, []string{"a", "a", "a", "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			loop := &graph.LoopDefinition{MaxAttempts: 5, Tiers: test.tiers}
			state := &batchState{numbers: map[string]int{}, ladders: map[string]*tierLadder{}}
			for i, path := range test.evidence {
				state.startAttempt("work", loop)
				request := nodeWork{endsLoop: state.forecast("work", loop)}
				work := completedNode{check: redWithPath(path)}
				worker := attemptWillRetry(context.Background(), request, work)
				if again := attemptWillRetry(context.Background(), request, work); again != worker {
					t.Fatalf("attempt %d: asking twice changed the answer", i+1)
				}
				coordinator := !state.exhausted("work", loop, work.check)
				if want := i < len(test.evidence)-1; worker != want || coordinator != want {
					t.Fatalf("attempt %d: worker=%t coordinator=%t, want %t", i+1, worker, coordinator, want)
				}
			}
		})
	}
}
