package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/gate"
	"agentplane/internal/runtime"
)

// F0.6 (ADR-0093): attempt_finished.duration_ms is the attempt's own time, from
// attempt_started to the return of its worker, although the results of a batch
// are recorded together (#534).

func attemptFinishes(result run.Result) []events.AttemptFinishedPayload {
	var got []events.AttemptFinishedPayload
	for _, e := range result.Events {
		if e.Type == events.AttemptFinished {
			got = append(got, e.Payload.(events.AttemptFinishedPayload))
		}
	}
	return got
}

func wantAttempts(t *testing.T, result run.Result, durations ...time.Duration) {
	t.Helper()
	finishes := attemptFinishes(result)
	if len(finishes) != len(durations) {
		t.Fatalf("attempt_finished = %+v, want %d", finishes, len(durations))
	}
	for i, p := range finishes {
		if p.DurationMS == nil {
			t.Fatalf("attempt %d (%s) has no duration", i+1, p.Outcome)
		}
		if got := time.Duration(*p.DurationMS) * time.Millisecond; got != durations[i] {
			t.Errorf("attempt %d (%s) took %s, want %s", i+1, p.Outcome, got, durations[i])
		}
	}
}

// loopWithPeer is a loop node "work" whose producer answers with its turn's
// verdict and error, and a peer in its batch. Both block on their first call.
func loopWithPeer(p *parallelRun, turn func(call int) (string, error)) (*graph.Definition, runtime.Executor) {
	def := loopDefinition(3)
	def.Nodes["peer"] = graph.NodeDefinition{Type: "shell"}
	calls := 0
	executor := compose(newLoopAdapter())
	executor.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		switch {
		case n.Type == "gate":
			return (gate.Executor{}).ExecuteNodeObserved(ctx, id, n, in, o)
		case id == "down":
			return nil, nil, nil
		case id == "peer":
			p.block(id)
			return nil, nil, nil
		}
		calls++
		if calls == 1 {
			p.block(id)
		}
		verdict, err := turn(calls)
		if err != nil {
			return nil, nil, err
		}
		value, err := graph.NewJSONValue(json.RawMessage(verdict))
		return map[string]graph.Value{"raw_metadata": value}, nil, err
	}
	return def, executor
}

// roadmap: F3.7-AC2
func TestAttemptDurationDoesNotCountTheWaitForTheBatch(t *testing.T) {
	cases := map[string]struct {
		verdict string
		err     error
		outcome string
	}{
		"accepted":        {verdict: `{"ok":true}`, outcome: "accepted"},
		"execution error": {err: errors.New("producer failed"), outcome: "execution_error"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newParallelRun("work", "peer")
			def, executor := loopWithPeer(p, func(int) (string, error) { return c.verdict, c.err })
			p.start(t, context.Background(), def, executor)
			p.clock.advance(2 * time.Second)
			p.clock.finish(t, p.releases["work"])
			p.clock.advance(5 * time.Second)
			close(p.releases["peer"])
			result := <-p.done
			wantAttempts(t, result, 2*time.Second)
			if got := attemptFinishes(result)[0].Outcome; got != c.outcome {
				t.Fatalf("outcome %q, want %q", got, c.outcome)
			}
			finished, _ := nodeFinish(t, result, "work")
			if finished.DurationMS == nil || *finished.DurationMS != 2000 {
				t.Errorf("node duration %v, want the attempt's 2000", finished.DurationMS)
			}
		})
	}
}

func TestCancelledAttemptDurationEndsWhenItsWorkerReturns(t *testing.T) {
	p := newParallelRun("work", "peer")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	def, executor := loopWithPeer(p, func(int) (string, error) { return "", context.Canceled })
	p.start(t, ctx, def, executor)
	p.clock.advance(2 * time.Second)
	cancel()
	p.clock.finish(t, p.releases["work"])
	p.clock.advance(5 * time.Second)
	close(p.releases["peer"])
	result := <-p.done
	wantAttempts(t, result, 2*time.Second)
	if got := attemptFinishes(result)[0].Outcome; got != "cancelled" {
		t.Fatalf("outcome %q", got)
	}
}

// Each attempt has its own time; the wait for the peer between them belongs to
// the node only.
func TestRetriedAttemptsEachReportTheirOwnTime(t *testing.T) {
	p := newParallelRun("work", "peer")
	def, executor := loopWithPeer(p, func(call int) (string, error) {
		if call == 1 {
			return `{"ok":false}`, nil
		}
		p.clock.advance(3 * time.Second)
		return `{"ok":true}`, nil
	})
	p.start(t, context.Background(), def, executor)
	p.clock.advance(2 * time.Second)
	p.clock.finish(t, p.releases["work"])
	p.clock.advance(5 * time.Second)
	close(p.releases["peer"])
	result := <-p.done
	wantAttempts(t, result, 2*time.Second, 3*time.Second)
	wantNode(t, result, "work", "succeeded", 10*time.Second)
}
