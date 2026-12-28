package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F1.6b section A: the tier ladder over existing-contract adapters.

// tierAdapter is loopAdapter under its own adapter ID.
type tierAdapter struct {
	*loopAdapter
	id agent.AdapterID
}

func (a tierAdapter) ID() agent.AdapterID { return a.id }

// ladder is a run fixture with two adapters, "cheap" and "strong".
type ladder struct {
	cheap, strong *loopAdapter
	executor      composition
}

func newLadder() *ladder {
	l := &ladder{cheap: newLoopAdapter(), strong: newLoopAdapter()}
	l.executor = composition{agents: agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{
		"cheap": tierAdapter{l.cheap, "cheap"}, "strong": tierAdapter{l.strong, "strong"},
	}}}
	return l
}

// varyEvidence gives every red Check Result evidence of its own.
func (l *ladder) varyEvidence() {
	base, checks := l.executor, 0
	l.executor.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type == "gate" {
			observe := o.Check
			o.Check = func(p events.GateCheckPayload) {
				checks++
				p.Evidence[0].Path = fmt.Sprintf("/variant%d", checks)
				observe(p)
			}
		}
		return base.ExecuteNodeObserved(ctx, id, n, in, o)
	}
}

func tieredLoopDefinition(cheap, strong int) *graph.Definition {
	d := loopDefinition(cheap + strong)
	work := d.Nodes["work"]
	delete(work.Config, "adapter")
	work.Loop.Tiers = []graph.LoopTier{{Adapter: "cheap", Attempts: cheap}, {Adapter: "strong", Attempts: strong}}
	return d
}

func (l *ladder) run(t *testing.T, d *graph.Definition) run.Result {
	t.Helper()
	r, err := runtime.Run(context.Background(), d, nil, l.executor, loopOptions())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func loopOptions() runtime.Options {
	return runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}}
}

func attemptStarts(r run.Result) []events.AttemptStartedPayload {
	var starts []events.AttemptStartedPayload
	for _, e := range r.Events {
		if p, ok := e.Payload.(events.AttemptStartedPayload); ok {
			starts = append(starts, p)
		}
	}
	return starts
}

func requireStarts(t *testing.T, r run.Result, want []events.AttemptStartedPayload) {
	t.Helper()
	if got := attemptStarts(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("attempts =\n%+v\nwant\n%+v", got, want)
	}
}

func requireIntervention(t *testing.T, r run.Result) {
	t.Helper()
	if r.State != run.RunFailed || r.Failure == nil || r.Failure.Kind != run.FailureNeedsIntervention {
		t.Fatalf("state=%s failure=%+v", r.State, r.Failure)
	}
}

// The ladder half of F1.6b-AC1: its literal text also needs the `model`
// adapter, which does not exist yet.
//
// roadmap: F1.6b-AC1
func TestTiersRunInOrderAndExhaustToNeedsIntervention(t *testing.T) {
	l := newLadder()
	r := l.run(t, tieredLoopDefinition(2, 1))
	requireIntervention(t, r)
	if len(l.cheap.calls) != 2 || len(l.strong.calls) != 1 {
		t.Fatalf("calls: cheap=%d strong=%d", len(l.cheap.calls), len(l.strong.calls))
	}
	requireStarts(t, r, []events.AttemptStartedPayload{
		{Number: 1, MaxAttempts: 3, Tier: 1, Adapter: "cheap"},
		{Number: 2, MaxAttempts: 3, Tier: 1, Adapter: "cheap"},
		{Number: 3, MaxAttempts: 3, Tier: 2, Adapter: "strong", EscalationReason: events.EscalationTierExhausted},
	})
	if got := outcomes(r); !reflect.DeepEqual(got, []string{"rejected", "rejected", "needs_intervention"}) {
		t.Fatalf("outcomes = %v", got)
	}
}

// roadmap: F1.6b-AC2
func TestIdenticalEvidenceEscalatesAfterTheSecondRed(t *testing.T) {
	l := newLadder()
	r := l.run(t, tieredLoopDefinition(3, 1))
	requireIntervention(t, r)
	requireStarts(t, r, []events.AttemptStartedPayload{
		{Number: 1, MaxAttempts: 4, Tier: 1, Adapter: "cheap"},
		{Number: 2, MaxAttempts: 4, Tier: 1, Adapter: "cheap"},
		{Number: 3, MaxAttempts: 4, Tier: 2, Adapter: "strong", EscalationReason: events.EscalationIdenticalEvidence},
	})
}

func TestDifferentEvidenceUsesTheWholeTier(t *testing.T) {
	l := newLadder()
	l.varyEvidence()
	r := l.run(t, tieredLoopDefinition(3, 2))
	requireIntervention(t, r)
	starts := attemptStarts(r)
	if len(l.cheap.calls) != 3 || len(l.strong.calls) != 2 || starts[3].EscalationReason != events.EscalationTierExhausted {
		t.Fatalf("cheap=%d strong=%d starts=%+v", len(l.cheap.calls), len(l.strong.calls), starts)
	}
	if text := r.Failure.Err.Error(); !strings.Contains(text, "budget exhausted") {
		t.Fatalf("failure = %q", text)
	}
}

// The last tier ends early too (ADR-0066 decision 3). Its first red repeats the
// evidence of the tier before it, which must not count: only reds of one tier
// are compared.
func TestIdenticalEvidenceEndsTheLastTier(t *testing.T) {
	l := newLadder()
	r := l.run(t, tieredLoopDefinition(1, 4))
	requireIntervention(t, r)
	if len(l.cheap.calls) != 1 || len(l.strong.calls) != 2 {
		t.Fatalf("calls: cheap=%d strong=%d", len(l.cheap.calls), len(l.strong.calls))
	}
	if text := r.Failure.Err.Error(); !strings.Contains(text, "identical check evidence") {
		t.Fatalf("failure = %q", text)
	}
}

// roadmap: F1.6b-AC2
// ADR-0066 decision 3 as amended (F1.6b-Q2 = A): a json_predicate Gate states the
// difference between two reds only in its reason, so another reason is another
// failure and only the third red, which repeats the second, ends the tier.
func TestRepetitionComparesTheReasonWhenEvidenceIsConstant(t *testing.T) {
	l := newLadder()
	l.strong.produce = func(_ context.Context, _ agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
		metadata := `{}`
		if n > 1 {
			metadata = `{"ok":false}`
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(metadata), ChangedFiles: []agent.ChangedFile{}}, nil
	}
	r := l.run(t, tieredLoopDefinition(1, 4))
	requireIntervention(t, r)
	var reasons []string
	for _, call := range l.strong.calls {
		for _, check := range events.AttemptCheckResults(r.Events, r.RunID, call.NodeRunID, call.AttemptID) {
			reasons = append(reasons, check.Reason)
		}
	}
	if want := []string{"predicate field missing", "predicate mismatch", "predicate mismatch"}; !reflect.DeepEqual(reasons, want) {
		t.Fatalf("reasons of the last tier = %v, want %v and no further attempt", reasons, want)
	}
}

func TestEscalationCarriesTheLatestRedFeedbackAndPublishesTheAcceptedTier(t *testing.T) {
	l := newLadder()
	l.strong.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{"ok":true}`), ChangedFiles: []agent.ChangedFile{}}, nil
	}
	accepted := 0
	l.executor.downstream = func(in map[string]graph.Value) {
		accepted++
		if raw, _ := in["result"].AsJSON(); string(raw) != `{"ok":true}` {
			t.Errorf("downstream got %s", raw)
		}
	}
	d := tieredLoopDefinition(2, 1)
	d.Units = []string{"work"}
	r := l.run(t, d)
	if r.State != run.RunSucceeded || accepted != 1 || len(l.strong.calls) != 1 {
		t.Fatalf("state=%s accepted=%d strong=%d", r.State, accepted, len(l.strong.calls))
	}
	last, call := l.cheap.calls[1], l.strong.calls[0]
	reds := events.AttemptCheckResults(r.Events, r.RunID, last.NodeRunID, last.AttemptID)
	if len(reds) != 1 || call.Feedback == nil || call.Feedback.PreviousAttemptID != last.AttemptID || !reflect.DeepEqual(call.Feedback.CheckResult, reds[0]) {
		t.Fatalf("feedback = %+v, want the red of attempt 2: %+v", call.Feedback, reds)
	}
	if call.Task != last.Task || call.NodeRunID != last.NodeRunID || call.AttemptID == last.AttemptID {
		t.Fatalf("strong call = %+v", call)
	}
}

// waitForDeadline is a producer that ends only when its attempt times out.
func waitForDeadline(ctx context.Context) (agent.AgentExecutionOutput, error) {
	<-ctx.Done()
	return agent.AgentExecutionOutput{}, ctx.Err()
}

func timedTieredRun(t *testing.T, l *ladder, d *graph.Definition) run.Result {
	t.Helper()
	timeout := 1
	work := d.Nodes["work"]
	work.TimeoutSeconds = &timeout
	d.Nodes["work"] = work
	options := loopOptions()
	options.TimeLimits = runtime.TimeLimits{SecondUnit: 500 * time.Millisecond}
	r, err := runtime.Run(context.Background(), d, nil, l.executor, options)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTimedOutAttemptConsumesTheTierAndEscalatesWithoutFeedback(t *testing.T) {
	l := newLadder()
	l.cheap.produce = func(ctx context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		return waitForDeadline(ctx)
	}
	r := timedTieredRun(t, l, tieredLoopDefinition(1, 1))
	requireIntervention(t, r)
	if starts := attemptStarts(r); len(starts) != 2 || starts[1].Tier != 2 || starts[1].EscalationReason != events.EscalationTierExhausted {
		t.Fatalf("starts = %+v", starts)
	}
	if l.strong.calls[0].Feedback != nil {
		t.Fatal("a timed-out attempt has no Check Result to feed back")
	}
}

func TestTimedOutAttemptBreaksTheRepetition(t *testing.T) {
	l := newLadder()
	red := l.cheap.produce
	l.cheap.produce = func(ctx context.Context, in agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
		if n == 2 {
			return waitForDeadline(ctx)
		}
		return red(ctx, in, n)
	}
	r := timedTieredRun(t, l, tieredLoopDefinition(5, 1))
	requireIntervention(t, r)
	// red, timeout, red, red: only attempts 3 and 4 are consecutive reds.
	if starts := attemptStarts(r); len(l.cheap.calls) != 4 || len(starts) != 5 || starts[4].EscalationReason != events.EscalationIdenticalEvidence {
		t.Fatalf("cheap=%d starts=%+v", len(l.cheap.calls), starts)
	}
}

func TestOperationalErrorDoesNotEscalate(t *testing.T) {
	l := newLadder()
	l.cheap.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{}, errors.New("provider process failed")
	}
	r := l.run(t, tieredLoopDefinition(2, 1))
	if r.State != run.RunFailed || r.Failure.Kind == run.FailureNeedsIntervention || len(l.cheap.calls) != 1 || len(l.strong.calls) != 0 {
		t.Fatalf("failure=%+v cheap=%d strong=%d", r.Failure, len(l.cheap.calls), len(l.strong.calls))
	}
}

func TestPreflightDetectsEveryTierBeforeAnyAttempt(t *testing.T) {
	for name, breakStrong := range map[string]func(*ladder){
		"not registered":         func(l *ladder) { delete(l.executor.agents.Adapters, "strong") },
		"no correction feedback": func(l *ladder) { l.strong.capable = nil },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLadder()
			breakStrong(l)
			_, err := runtime.Run(context.Background(), tieredLoopDefinition(2, 1), nil, l.executor, loopOptions())
			var preflight *run.PreflightError
			if !errors.As(err, &preflight) || !strings.Contains(preflight.Diagnostics.Diagnostics[0].Message, `loop.tiers[1] adapter "strong"`) {
				t.Fatalf("err = %v, want a preflight error naming the tier", err)
			}
			if len(l.cheap.calls) != 0 {
				t.Fatal("an attempt ran before every tier was checked")
			}
		})
	}
}

func TestPreflightDetectsARepeatedAdapterOnce(t *testing.T) {
	l := newLadder()
	d := tieredLoopDefinition(1, 1)
	d.Nodes["work"].Loop.Tiers[1].Adapter = "cheap"
	l.strong.capable = nil // not named by the graph, so never asked
	r := l.run(t, d)
	requireIntervention(t, r)
	// One detection at preflight and one per attempt.
	if l.cheap.detect != 3 || l.strong.detect != 0 {
		t.Fatalf("detections: cheap=%d strong=%d", l.cheap.detect, l.strong.detect)
	}
}

// roadmap: F1.6b-AC8
func TestLoopWithoutTiersRecordsNoTierFacts(t *testing.T) {
	a := newLoopAdapter()
	r, err := runtime.Run(context.Background(), loopDefinition(4), nil, compose(a), loopOptions())
	if err != nil {
		t.Fatal(err)
	}
	requireIntervention(t, r)
	// Identical evidence never shortens a loop without tiers.
	requireStarts(t, r, []events.AttemptStartedPayload{
		{Number: 1, MaxAttempts: 4}, {Number: 2, MaxAttempts: 4}, {Number: 3, MaxAttempts: 4}, {Number: 4, MaxAttempts: 4},
	})
	if text := r.Failure.Err.Error(); text != "correction attempt budget exhausted; intervention required" {
		t.Fatalf("failure = %q", text)
	}
}
