package runtime_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.4 D4 (F3.3 T7): the run limit counts the time spent running, summed over
// the process segments of the log. The run clock is a fake one. The armed timer
// is a real one, so a unit is long enough that it never fires here.

const unit = time.Minute

type handClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *handClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *handClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// lineGraph is a -> b -> c, so the order of the nodes is fixed.
func lineGraph() *graph.Definition {
	out := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}
	in := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString, Required: true}}
	return &graph.Definition{
		ID: "line", Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell", Outputs: out}, "b": {Type: "shell", Inputs: in, Outputs: out}, "c": {Type: "shell", Inputs: in, Outputs: out}},
		Edges: []graph.EdgeDefinition{{From: "a.outputs.value", To: "b.inputs.value"}, {From: "b.outputs.value", To: "c.inputs.value"}},
	}
}

// ranProcesses is a run under limit that a first process ran for 20 units, until
// b had started. With two, a second one ran another 30, until c had started. A
// thousand units pass before each new process.
type ranProcesses struct {
	crashed
	clock *handClock
	limit time.Duration
}

func (r ranProcesses) options(log *failingLog) runtime.Options {
	options := baseOptions(log, r.values)
	options.Clock, options.MaxConcurrency = r.clock, 1
	options.TimeLimits.RunTimeoutCap = r.limit
	return options
}

func (r ranProcesses) takes(node string, d time.Duration) *scripted {
	return &scripted{hook: func(_ context.Context, id string) error {
		if id == node {
			r.clock.advance(d)
		}
		return nil
	}}
}

func (r ranProcesses) plan(t *testing.T, retry string) runtime.Resumption {
	t.Helper()
	facts := r.facts()
	facts.RunLimit = &r.limit
	selection := resume.Selection{}
	if retry != "" {
		selection.Retry = []string{retry}
	}
	return r.resumption(t, facts, selection)
}

// cutAt keeps the log up to the node_started of node.
func cutAt(log []events.Event, node string) []events.Event {
	i := slices.IndexFunc(log, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == node })
	return slices.Clone(log[:i+1])
}

func firstProcess(t *testing.T, limit time.Duration) ranProcesses {
	t.Helper()
	r := ranProcesses{clock: &handClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, limit: limit}
	r.crashed = crashed{definition: lineGraph(), values: &valueShelf{}}
	log := &failingLog{}
	if _, err := runtime.Run(context.Background(), r.definition, nil, r.takes("a", 20*unit), r.options(log)); err != nil {
		t.Fatal(err)
	}
	r.log = cutAt(log.accepted, "b")
	r.clock.advance(1000 * unit)
	return r
}

func secondProcess(t *testing.T, limit time.Duration) ranProcesses {
	t.Helper()
	r := firstProcess(t, limit)
	log := &failingLog{}
	if _, err := runtime.Resume(context.Background(), r.definition, r.plan(t, "b"), r.takes("b", 30*unit), r.options(log)); err != nil {
		t.Fatal(err)
	}
	r.log = append(r.log, cutAt(log.accepted, "c")...)
	r.clock.advance(1000 * unit)
	return r
}

// A used-up limit, exactly used up included, ends the run without a node.
func TestResumeExpiredDeadlineStartsNoNode(t *testing.T) {
	cases := map[string]struct {
		processes func(*testing.T, time.Duration) ranProcesses
		limit     time.Duration
		ran       time.Duration
	}{
		"two processes, exactly used up":   {firstProcess, 20 * unit, 20 * unit},
		"two processes, over":              {firstProcess, 19 * unit, 20 * unit},
		"three processes, exactly used up": {secondProcess, 50 * unit, 50 * unit},
		"three processes, over":            {secondProcess, 49 * unit, 50 * unit},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := c.processes(t, c.limit)
			executor, log := &scripted{}, &failingLog{}
			result, err := runtime.Resume(context.Background(), r.definition, r.plan(t, ""), executor, r.options(log))
			if err != nil || result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
				t.Fatalf("%s %s %v", result.State, result.Reason, err)
			}
			if len(executor.calls) != 0 || log.count(events.NodeStarted, "") != 0 {
				t.Fatalf("executed %v, appended %v", executor.calls, summary(log.accepted))
			}
			finished := log.accepted[len(log.accepted)-1].Payload.(events.RunFinishedPayload)
			if finished.DurationMS != c.ran.Milliseconds() {
				t.Errorf("duration = %dms, want only the %s the processes ran", finished.DurationMS, c.ran)
			}
		})
	}
}

// One unit left still starts what remains, with that unit as its limit.
func TestResumeWithTimeLeftStillStarts(t *testing.T) {
	for name, c := range map[string]struct {
		processes func(*testing.T, time.Duration) ranProcesses
		limit     time.Duration
		retry     string
		calls     []string
	}{
		"after one process":   {firstProcess, 21 * unit, "b", []string{"b", "c"}},
		"after two processes": {secondProcess, 51 * unit, "c", []string{"c"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := c.processes(t, c.limit)
			resumption := r.plan(t, c.retry)
			if resumption.Plan.Remaining == nil || *resumption.Plan.Remaining != unit {
				t.Fatalf("remaining = %v", resumption.Plan.Remaining)
			}
			executor := &scripted{}
			result, err := runtime.Resume(context.Background(), r.definition, resumption, executor, r.options(&failingLog{}))
			if err != nil || result.State != run.RunSucceeded || !slices.Equal(executor.calls, c.calls) {
				t.Fatalf("%s %v %v", result.State, executor.calls, err)
			}
		})
	}
}
