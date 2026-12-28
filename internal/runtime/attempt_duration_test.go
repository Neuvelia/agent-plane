package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"agentplane/internal/adapter/system"
	"agentplane/internal/adapter/yamlgraph"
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

// stampClock is a hand-moved clock that reports the first reading a worker takes
// as it returns, among all the other readings of a run.
type stampClock struct {
	handClock
	once    sync.Once
	stamped chan struct{}
}

func (c *stampClock) Now() time.Time {
	now := c.handClock.Now()
	callers := make([]uintptr, 4)
	frames := goruntime.CallersFrames(callers[:goruntime.Callers(2, callers)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".(*runMachine).stamped") {
			c.once.Do(func() { close(c.stamped) })
		}
		if !more {
			return now
		}
	}
}

// A timed-out attempt ends when its executor returns, and an abandoned one when
// the scheduler stops waiting, not when the batch with its slow peer is accepted
// (ADR-0093 decision 2).
func TestTimedOutAttemptDurationDoesNotCountTheWaitForTheBatch(t *testing.T) {
	for name, ignoresCancel := range map[string]bool{"returned": false, "abandoned": true} {
		t.Run(name, func(t *testing.T) {
			clock := &stampClock{stamped: make(chan struct{})}
			clock.now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			release, never := make(chan struct{}), make(chan struct{})
			defer close(never)
			def := loopDefinition(1)
			def.Nodes["peer"] = graph.NodeDefinition{Type: "shell"}
			timeout, work := 1, def.Nodes["work"]
			work.TimeoutSeconds = &timeout
			def.Nodes["work"] = work
			executor := compose(newLoopAdapter())
			executor.hook = func(ctx context.Context, id string, _ graph.NodeDefinition, _ map[string]graph.Value, _ runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
				if id == "peer" {
					<-release
					return nil, nil, nil
				}
				clock.advance(2 * time.Second)
				if ignoresCancel {
					<-never
				}
				<-ctx.Done()
				return nil, nil, ctx.Err()
			}
			options := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: clock, IDs: system.IDs{}, MaxConcurrency: 2,
				TimeLimits: runtime.TimeLimits{SecondUnit: 20 * time.Millisecond, AbandonBound: 50 * time.Millisecond}}
			done := make(chan run.Result, 1)
			go func() {
				result, err := runtime.Run(context.Background(), def, nil, executor, options)
				if err != nil {
					t.Error(err)
				}
				done <- result
			}()
			select {
			case <-clock.stamped:
			case <-time.After(5 * time.Second): // failure guard, not synchronization
				t.Error("the worker did not return")
			}
			clock.advance(5 * time.Second)
			close(release)
			result := <-done
			wantAttempts(t, result, 2*time.Second)
			want := "timeout"
			if ignoresCancel {
				want = "execution_error" // the node ends failed with kind shutdown
			}
			if got := attemptFinishes(result)[0].Outcome; got != want {
				t.Fatalf("outcome %q, want %q", got, want)
			}
			abandoned := false
			for _, e := range result.Events {
				abandoned = abandoned || e.Type == events.ExecutorAbandoned
			}
			if abandoned != ignoresCancel {
				t.Errorf("executor_abandoned = %v", abandoned)
			}
		})
	}
}
