package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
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

// peerLoop is a loop node "work" whose producer answers with its turn's verdict
// and error, and a node in its first batch that runs peer.
func peerLoop(peer func(), turn func(ctx context.Context, call int) (string, error)) (*graph.Definition, composition) {
	def := loopDefinition(3)
	def.Nodes["peer"] = graph.NodeDefinition{Type: "shell"}
	calls := 0
	executor := compose(newLoopAdapter())
	executor.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		switch {
		case n.Type == "gate":
			return (gate.Executor{}).ExecuteNodeObserved(ctx, id, n, in, o)
		case id == "peer":
			peer()
			return nil, nil, nil
		case id != "work":
			return nil, nil, nil
		}
		calls++
		verdict, err := turn(ctx, calls)
		if err != nil {
			return nil, nil, err
		}
		value, err := graph.NewJSONValue(json.RawMessage(verdict))
		return map[string]graph.Value{"raw_metadata": value}, nil, err
	}
	return def, executor
}

// timedLoop is a peerLoop for a synctest bubble, whose time passes only while
// every goroutine waits: the durations are exact and do not depend on how often
// the runtime reads the clock.
func timedLoop(peerTime time.Duration, turn func(ctx context.Context, call int) (string, error)) (*graph.Definition, composition) {
	return peerLoop(func() { time.Sleep(peerTime) }, turn)
}

func runTimed(t *testing.T, ctx context.Context, def *graph.Definition, executor runtime.Executor, clock interface{ Now() time.Time }, limits runtime.TimeLimits) run.Result {
	t.Helper()
	result, err := runtime.Run(ctx, def, nil, executor, runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: clock, IDs: system.IDs{}, MaxConcurrency: 2, TimeLimits: limits})
	if err != nil {
		t.Fatal(err)
	}
	return result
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
			synctest.Test(t, func(t *testing.T) {
				def, executor := timedLoop(7*time.Second, func(context.Context, int) (string, error) {
					time.Sleep(2 * time.Second)
					return c.verdict, c.err
				})
				result := runTimed(t, context.Background(), def, executor, system.Clock{}, runtime.TimeLimits{})
				wantAttempts(t, result, 2*time.Second)
				if got := attemptFinishes(result)[0].Outcome; got != c.outcome {
					t.Fatalf("outcome %q, want %q", got, c.outcome)
				}
				finished, _ := nodeFinish(t, result, "work")
				if finished.DurationMS == nil || *finished.DurationMS != 2000 {
					t.Errorf("node duration %v, want the attempt's 2000", finished.DurationMS)
				}
			})
		})
	}
}

func TestCancelledAttemptDurationEndsWhenItsWorkerReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		def, executor := timedLoop(7*time.Second, func(ctx context.Context, _ int) (string, error) {
			time.Sleep(2 * time.Second)
			cancel()
			return "", ctx.Err()
		})
		result := runTimed(t, ctx, def, executor, system.Clock{}, runtime.TimeLimits{})
		wantAttempts(t, result, 2*time.Second)
		if got := attemptFinishes(result)[0].Outcome; got != "cancelled" {
			t.Fatalf("outcome %q", got)
		}
	})
}

// Each attempt has its own time; the wait for the peer between them belongs to
// the node only.
func TestRetriedAttemptsEachReportTheirOwnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		def, executor := timedLoop(7*time.Second, func(_ context.Context, call int) (string, error) {
			if call == 1 {
				time.Sleep(2 * time.Second)
				return `{"ok":false}`, nil
			}
			time.Sleep(3 * time.Second)
			return `{"ok":true}`, nil
		})
		result := runTimed(t, context.Background(), def, executor, system.Clock{}, runtime.TimeLimits{})
		wantAttempts(t, result, 2*time.Second, 3*time.Second)
		wantNode(t, result, "work", "succeeded", 10*time.Second)
	})
}

// A timed-out attempt ends when its executor returns, and an abandoned one when
// the scheduler stops waiting, not when the batch with its slow peer is accepted
// (ADR-0093 decision 2).
func TestTimedOutAttemptDurationDoesNotCountTheWaitForTheBatch(t *testing.T) {
	cases := map[string]struct {
		ignoresCancel bool
		outcome       string
		duration      time.Duration
	}{
		"returned":  {outcome: "timeout", duration: 2 * time.Second},
		"abandoned": {ignoresCancel: true, outcome: "execution_error", duration: 3 * time.Second}, // the node ends failed with kind shutdown
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				never := make(chan struct{})
				defer close(never)
				def, executor := timedLoop(7*time.Second, func(ctx context.Context, _ int) (string, error) {
					if c.ignoresCancel {
						<-never
					}
					<-ctx.Done()
					return "", ctx.Err()
				})
				timeout, work := 2, def.Nodes["work"]
				work.TimeoutSeconds, work.Loop.MaxAttempts = &timeout, 1
				def.Nodes["work"] = work
				result := runTimed(t, context.Background(), def, executor, system.Clock{}, runtime.TimeLimits{AbandonBound: time.Second})
				wantAttempts(t, result, c.duration)
				if got := attemptFinishes(result)[0].Outcome; got != c.outcome {
					t.Fatalf("outcome %q, want %q", got, c.outcome)
				}
				wantNode(t, result, "peer", "succeeded", 7*time.Second)
				abandoned := slices.ContainsFunc(result.Events, func(e events.Event) bool { return e.Type == events.ExecutorAbandoned })
				if abandoned != c.ignoresCancel {
					t.Errorf("executor_abandoned = %v", abandoned)
				}
			})
		})
	}
}

// A wall clock that steps back while an attempt runs gives zero, not a negative
// duration, which the event contract rejects.
func TestAttemptDurationIsNeverNegative(t *testing.T) {
	clock := &handClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	def, executor := peerLoop(func() {}, func(context.Context, int) (string, error) {
		clock.advance(-2 * time.Second)
		return `{"ok":true}`, nil
	})
	wantAttempts(t, runTimed(t, context.Background(), def, executor, clock, runtime.TimeLimits{}), 0)
}

// attemptTimes is what a log says about its attempts: outcome and duration of
// each one, "open" for one without an end.
func attemptTimes(log []events.Event) []string {
	var got []string
	at := map[events.AttemptID]int{}
	for _, e := range log {
		switch p := e.Payload.(type) {
		case events.AttemptStartedPayload:
			at[e.AttemptID] = len(got)
			got = append(got, "open")
		case events.AttemptFinishedPayload:
			text := p.Outcome + " unknown"
			if p.DurationMS != nil {
				text = p.Outcome + " " + (time.Duration(*p.DurationMS) * time.Millisecond).String()
			}
			got[at[e.AttemptID]] = text
		}
	}
	return got
}

// A hangup stops attempt 2 of a resumable run (ADR-0091). Attempt 1 keeps its
// own time. The process that stopped attempt 2 records how long it ran, unless
// it dies first; the stopped node has no end and no duration either way. The
// attempt after the resume counts neither the first process nor the pause.
//
// roadmap: F3.7-AC2
func TestAttemptDurationsAcrossAHangupAndAResume(t *testing.T) {
	cases := map[string]struct {
		dies    bool
		stopped string
	}{
		"the stop is recorded":            {stopped: "cancelled 1.5s"},
		"the process dies while stopping": {dies: true, stopped: "open"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, hangUp := hangupContext(t)
				def, executor := timedLoop(7*time.Second, func(ctx context.Context, call int) (string, error) {
					if call == 1 {
						time.Sleep(2 * time.Second)
						return `{"ok":false}`, nil
					}
					time.Sleep(time.Second)
					hangUp()
					<-ctx.Done()
					time.Sleep(500 * time.Millisecond) // the stop itself
					return "", ctx.Err()
				})
				s := runSuspended(t, ctx, def, executor, nil)
				if s.result.State != run.RunInterrupted || s.log.count(events.NodeFinished, "work") != 0 {
					t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
				}
				if c.dies {
					s.log.accepted = slices.DeleteFunc(s.log.accepted, func(e events.Event) bool {
						return e.Type == events.AttemptFinished && e.Payload.(events.AttemptFinishedPayload).Outcome == "cancelled"
					})
				}
				if got, want := attemptTimes(s.log.accepted), []string{"rejected 2s", c.stopped}; !slices.Equal(got, want) {
					t.Fatalf("attempts %q, want %q", got, want)
				}

				time.Sleep(time.Hour)
				_, again := timedLoop(0, func(context.Context, int) (string, error) {
					time.Sleep(3 * time.Second)
					return `{"ok":true}`, nil
				})
				log, crashed := &failingLog{}, s.crashed(def)
				result := crashed.resume(t, crashed.retry(t, "work"), again, log)
				if result.State != run.RunSucceeded {
					t.Fatalf("resumed run %s: %+v", result.State, result.Failure)
				}
				if got, want := attemptTimes(log.accepted), []string{"accepted 3s"}; !slices.Equal(got, want) {
					t.Fatalf("attempts of the resume %q, want %q", got, want)
				}
				finished := nodeEvents(log.accepted, "work", events.NodeFinished)
				if len(finished) != 1 || *finished[0].Payload.(events.NodeFinishedPayload).DurationMS != 3000 {
					t.Fatalf("node_finished of the resume %+v", finished)
				}
			})
		})
	}
}
