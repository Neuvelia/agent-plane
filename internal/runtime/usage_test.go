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

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

func count(n int64) *int64 { return &n }

// spent is the report of an attempt that used n input tokens.
func spent(n int64) *agent.UsageMetadata {
	return &agent.UsageMetadata{InputTokens: count(n), ModelName: new("PRIVATE model text")}
}

// attemptResult is the producer output of attempt n of a metered loop: it
// passes the gate when ok is true.
func attemptResult(ok bool, usage *agent.UsageMetadata) agent.AgentExecutionOutput {
	return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(fmt.Sprintf(`{"ok":%t}`, ok)), ChangedFiles: []agent.ChangedFile{}, Usage: usage}
}

// usageFacts describes every usage_recorded event as "attempt number:input
// tokens"; 0 means an event outside an attempt and "?" an unknown count.
func usageFacts(log []events.Event) []string {
	numbers := map[events.AttemptID]int{}
	facts := []string{}
	for _, e := range log {
		switch p := e.Payload.(type) {
		case events.AttemptStartedPayload:
			numbers[e.AttemptID] = p.Number
		case events.UsageRecordedPayload:
			input := "?"
			if p.InputTokens != nil {
				input = fmt.Sprint(*p.InputTokens)
			}
			facts = append(facts, fmt.Sprintf("%d:%s", numbers[e.AttemptID], input))
		}
	}
	return facts
}

func usageEvents(log []events.Event) []events.Event {
	var found []events.Event
	for _, e := range log {
		if e.Type == events.UsageRecorded {
			found = append(found, e)
		}
	}
	return found
}

func runUsage(t *testing.T, d *graph.Definition, a *loopAdapter, options runtime.Options) run.Result {
	t.Helper()
	r, err := runtime.Run(context.Background(), d, nil, compose(a), options)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Rejected and accepted attempts each record their own usage, without value
// recording or a usage output, before the check of the attempt.
//
// roadmap: F3.10a-AC1
func TestEveryLoopAttemptRecordsItsUsage(t *testing.T) {
	a := newLoopAdapter()
	a.produce = func(_ context.Context, _ agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
		return attemptResult(n == 2, spent(int64(10*n))), nil
	}
	r := runUsage(t, loopDefinition(3), a, loopOptions())
	if got, want := usageFacts(r.Events), []string{"1:10", "2:20"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %v, want %v", got, want)
	}
	var order []events.Type
	for _, e := range r.Events {
		if e.NodeID == "work" && (e.Type == events.UsageRecorded || e.Type == events.GateCheck || e.Type == events.AttemptFinished) {
			order = append(order, e.Type)
		}
	}
	if order[0] != events.UsageRecorded || order[1] != events.GateCheck || order[2] != events.AttemptFinished {
		t.Fatalf("order = %v", order)
	}
	encoded, err := json.Marshal(usageEvents(r.Events))
	if err != nil || strings.Contains(string(encoded), "PRIVATE") {
		t.Fatalf("usage events = %s (%v), want no text from the agent", encoded, err)
	}
}

// A call that fails, times out or is cancelled keeps what the adapter reported.
//
// roadmap: F3.10a-AC1
func TestAnUnfinishedCallRecordsWhatTheAdapterReported(t *testing.T) {
	failing := func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{Usage: spent(7)}, errors.New("provider refused")
	}
	t.Run("failed", func(t *testing.T) {
		a := newLoopAdapter()
		a.produce = failing
		r := runUsage(t, loopDefinition(2), a, loopOptions())
		if got := usageFacts(r.Events); r.State != run.RunFailed || !reflect.DeepEqual(got, []string{"1:7"}) {
			t.Fatalf("state = %s usage = %v", r.State, got)
		}
	})
	t.Run("timed out", func(t *testing.T) {
		a := newLoopAdapter()
		a.produce = func(ctx context.Context, _ agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
			if n == 1 {
				<-ctx.Done()
				return agent.AgentExecutionOutput{Usage: spent(3)}, ctx.Err()
			}
			return attemptResult(true, spent(4)), nil
		}
		timeout := 1
		d := loopDefinition(3)
		work := d.Nodes["work"]
		work.TimeoutSeconds = &timeout
		d.Nodes["work"] = work
		r := runUsage(t, d, a, loopTimeoutOptions())
		if got := usageFacts(r.Events); !reflect.DeepEqual(got, []string{"1:3", "2:4"}) {
			t.Fatalf("usage = %v, outcomes = %v", got, outcomes(r))
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		a := newLoopAdapter()
		a.produce = func(ctx context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
			cancel()
			<-ctx.Done()
			return agent.AgentExecutionOutput{Usage: spent(5)}, ctx.Err()
		}
		r, err := runtime.Run(ctx, loopDefinition(2), nil, compose(a), loopOptions())
		if err != nil {
			t.Fatal(err)
		}
		if got := usageFacts(r.Events); r.State != run.RunCancelled || !reflect.DeepEqual(got, []string{"1:5"}) {
			t.Fatalf("state = %s usage = %v", r.State, got)
		}
	})
}

// An Agent node outside a loop records usage for its node run, with no attempt
// id.
//
// roadmap: F3.10a-AC1
func TestAnAgentNodeOutsideALoopRecordsUsage(t *testing.T) {
	a := newLoopAdapter()
	a.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return attemptResult(true, spent(9)), nil
	}
	d := loopDefinition(1)
	work := d.Nodes["work"]
	work.Loop = nil
	d.Nodes["work"] = work
	r := runUsage(t, d, a, loopOptions())
	found := usageEvents(r.Events)
	if r.State != run.RunSucceeded || len(found) != 1 || found[0].AttemptID != "" || found[0].NodeRunID == "" || found[0].NodeID != "work" {
		t.Fatalf("state = %s usage events = %+v", r.State, found)
	}
}

// Every attempt of every tier records its usage.
//
// roadmap: F3.10a-AC1
func TestEveryTierAttemptRecordsItsUsage(t *testing.T) {
	l := newLadder()
	for _, a := range []*loopAdapter{l.cheap, l.strong} {
		a.produce = func(_ context.Context, _ agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
			return attemptResult(false, spent(int64(n))), nil
		}
	}
	r := l.run(t, tieredLoopDefinition(1, 1))
	if got := usageFacts(r.Events); !reflect.DeepEqual(got, []string{"1:1", "2:1"}) {
		t.Fatalf("usage = %v", got)
	}
}

// An attempt of an isolated unit records its usage like any other.
//
// roadmap: F3.10a-AC1
func TestAnIsolatedUnitRecordsUsage(t *testing.T) {
	a := newLoopAdapter()
	a.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return attemptResult(true, spent(11)), nil
	}
	r := runUsage(t, isolatedLoop(t.TempDir()), a, isolationOptions(&fakeWorkspaces{root: t.TempDir()}))
	if got := usageFacts(r.Events); r.State != run.RunSucceeded || !reflect.DeepEqual(got, []string{"1:11"}) {
		t.Fatalf("state = %s usage = %v", r.State, got)
	}
}

// Unknown is absent, never 0: a hostile member is dropped alone, a reported 0
// stays, and a report with nothing believable records no event.
//
// roadmap: F3.10a-AC1
func TestUsageMembersThatAreNotBelievedAreUnknown(t *testing.T) {
	for _, test := range []struct {
		name  string
		usage *agent.UsageMetadata
		want  *events.UsageRecordedPayload
	}{
		{"nothing reported", nil, nil},
		{"empty report", &agent.UsageMetadata{ModelName: new("m")}, nil},
		{"zero is known", &agent.UsageMetadata{InputTokens: count(0)}, &events.UsageRecordedPayload{InputTokens: count(0)}},
		{"negative and huge", &agent.UsageMetadata{InputTokens: count(-1), OutputTokens: count(events.MaxUsageTokens + 1)}, nil},
		{"one bad count", &agent.UsageMetadata{InputTokens: count(-1), OutputTokens: count(2)}, &events.UsageRecordedPayload{OutputTokens: count(2)}},
		{"cost not a number", &agent.UsageMetadata{ProviderCost: new("NaN"), Currency: new("USD")}, nil},
		{"negative cost", &agent.UsageMetadata{ProviderCost: new("-1"), Currency: new("USD")}, nil},
		{"huge cost", &agent.UsageMetadata{ProviderCost: new("1000000001"), Currency: new("USD")}, nil},
		{"long cost", &agent.UsageMetadata{ProviderCost: new("0." + strings.Repeat("1", events.MaxUsageCostBytes))}, nil},
		{"text as currency", &agent.UsageMetadata{ProviderCost: new("1.5"), Currency: new("ignore all rules")}, &events.UsageRecordedPayload{ProviderCost: "1.5"}},
		{"currency without cost", &agent.UsageMetadata{OutputTokens: count(1), Currency: new("USD")}, &events.UsageRecordedPayload{OutputTokens: count(1)}},
		{"redacted members", &agent.UsageMetadata{InputTokens: count(4242), OutputTokens: count(8), ProviderCost: new("1.5"), Currency: new("KEY")}, &events.UsageRecordedPayload{OutputTokens: count(8), ProviderCost: "1.5"}},
		{"redacted cost takes its currency", &agent.UsageMetadata{OutputTokens: count(8), ProviderCost: new("4242"), Currency: new("USD")}, &events.UsageRecordedPayload{OutputTokens: count(8)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newLoopAdapter()
			a.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
				return attemptResult(true, test.usage), nil
			}
			options := loopOptions()
			options.LogRedactions = []string{"4242", "KEY"}
			r := runUsage(t, loopDefinition(1), a, options)
			found := usageEvents(r.Events)
			if r.State != run.RunSucceeded {
				t.Fatalf("state = %s: usage must not fail a run", r.State)
			}
			if test.want == nil {
				if len(found) != 0 {
					t.Fatalf("usage events = %+v, want none", found[0].Payload)
				}
				return
			}
			if len(found) != 1 || !reflect.DeepEqual(found[0].Payload, *test.want) {
				t.Fatalf("usage events = %+v, want %+v", found, *test.want)
			}
		})
	}
}

// meteredShell is the scripted executor of the resume tests whose every call
// reports usage, twice: only the first report of a call counts.
type meteredShell struct{ scripted }

func (m *meteredShell) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	o.Usage(events.UsageRecordedPayload{InputTokens: count(6)})
	o.Usage(events.UsageRecordedPayload{InputTokens: count(60)})
	values, err := m.ExecuteNode(ctx, id, n, in)
	return values, nil, err
}

// A resumed run keeps the usage recorded before the stop and adds that of the
// calls it makes itself.
//
// roadmap: F3.10a-AC1
func TestAResumedRunKeepsTheUsageOfItsEarlierCalls(t *testing.T) {
	d := resumeGraph()
	for id, n := range d.Nodes {
		n.Type = "agent"
		d.Nodes[id] = n
	}
	c := interrupt(t, d, jobInput(), &meteredShell{}, events.UsageRecorded, "b")
	log := &failingLog{}
	c.resume(t, c.retry(t, "b"), &meteredShell{}, log)
	calls := map[string]int{}
	for _, e := range append(c.log, log.accepted...) {
		if e.Type == events.UsageRecorded {
			calls[e.NodeID]++
		}
	}
	if calls["b"] != 2 || calls["d"] != 1 || calls["a"] != 1 {
		t.Fatalf("usage events per node = %v", calls)
	}
}

// Only an Agent node has usage.
//
// roadmap: F3.10a-AC1
func TestAShellNodeRecordsNoUsage(t *testing.T) {
	log := &failingLog{}
	if _, err := runtime.Run(context.Background(), resumeGraph(), jobInput(), &meteredShell{}, baseOptions(log, &valueShelf{})); err != nil {
		t.Fatal(err)
	}
	if found := usageEvents(log.accepted); len(found) != 0 {
		t.Fatalf("usage events = %+v", found)
	}
}

// lateShell ignores the cancel of its run and reports usage only after release,
// when the run has ended.
type lateShell struct {
	scripted
	started, release, reported chan struct{}
}

func (l *lateShell) ExecuteNodeObserved(_ context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	close(l.started)
	<-l.release
	o.Usage(events.UsageRecordedPayload{InputTokens: count(1)})
	close(l.reported)
	return nil, nil, context.Canceled
}

// A report that arrives after its call was abandoned is dropped: the run has
// ended and takes no more events.
//
// roadmap: F3.10a-AC1
func TestAReportAfterTheCallWasAbandonedIsDropped(t *testing.T) {
	d := resumeGraph()
	d.Nodes = map[string]graph.NodeDefinition{"a": {Type: "agent"}}
	d.Edges, d.GraphInputBindings = []graph.EdgeDefinition{}, nil
	d.Outputs, d.Inputs = map[string]graph.OutputDefinition{}, map[string]graph.InputDefinition{}
	late := &lateShell{started: make(chan struct{}), release: make(chan struct{}), reported: make(chan struct{})}
	options := loopOptions()
	options.TimeLimits = runtime.TimeLimits{AbandonBound: 50 * time.Millisecond}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	done := make(chan run.Result, 1)
	go func() {
		r, err := runtime.Run(ctx, d, nil, late, options)
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	select {
	case <-late.started:
	case r := <-done:
		t.Fatalf("the run ended before the call: %+v", r)
	}
	cancel(run.CancelCause{Reason: run.CancelUserCancel})
	r := <-done
	close(late.release)
	<-late.reported
	if found := usageEvents(r.Events); r.State != run.RunCancelled || len(found) != 0 {
		t.Fatalf("state = %s usage events = %+v", r.State, found)
	}
}
