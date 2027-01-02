package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F0.6: duration_ms is the node's own time, from node_started to the return of
// its worker, also when its result waits to be recorded (#511).

// watchedClock is a hand-moved clock that reports its next reading.
type watchedClock struct {
	handClock
	mu   sync.Mutex
	read chan struct{}
}

func (c *watchedClock) Now() time.Time {
	now := c.handClock.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.read != nil {
		close(c.read)
		c.read = nil
	}
	return now
}

// finish releases the only worker that can act and waits until it has read the
// clock, so that a later advance cannot belong to its node.
func (c *watchedClock) finish(t *testing.T, release chan<- struct{}) {
	t.Helper()
	read := make(chan struct{})
	c.mu.Lock()
	c.read = read
	c.mu.Unlock()
	close(release)
	select {
	case <-read:
	case <-time.After(5 * time.Second): // failure guard, not synchronization
		t.Error("the worker did not read the clock when it returned")
	}
}

// parallelRun is a run of two nodes whose executor calls end on command.
type parallelRun struct {
	clock    watchedClock
	options  runtime.Options
	started  chan string
	releases map[string]chan struct{}
	done     chan run.Result
}

func newParallelRun(first, second string) *parallelRun {
	p := &parallelRun{started: make(chan string, 2), done: make(chan run.Result, 1),
		releases: map[string]chan struct{}{first: make(chan struct{}), second: make(chan struct{})}}
	p.clock.now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	p.options = runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: &p.clock, IDs: system.IDs{}, MaxConcurrency: 2}
	return p
}

func (p *parallelRun) block(id string) {
	p.started <- id
	<-p.releases[id]
}

func (p *parallelRun) start(t *testing.T, ctx context.Context, def *graph.Definition, executor runtime.Executor) {
	t.Helper()
	go func() {
		result, err := runtime.Run(ctx, def, nil, executor, p.options)
		if err != nil {
			t.Error(err)
		}
		p.done <- result
	}()
	for range 2 {
		select {
		case <-p.started:
		case result := <-p.done:
			t.Fatalf("the run ended before both nodes started: %s", result.State)
		}
	}
}

func nodeFinish(t *testing.T, result run.Result, id string) (events.NodeFinishedPayload, time.Time) {
	t.Helper()
	for _, e := range result.Events {
		if e.Type == events.NodeFinished && e.NodeID == id {
			return e.Payload.(events.NodeFinishedPayload), e.Timestamp
		}
	}
	t.Fatalf("no node_finished for %q", id)
	return events.NodeFinishedPayload{}, time.Time{}
}

func wantNode(t *testing.T, result run.Result, id, status string, duration time.Duration) {
	t.Helper()
	finished, _ := nodeFinish(t, result, id)
	if finished.DurationMS == nil {
		t.Fatalf("%s: status %s without a duration, want %s", id, finished.Status, status)
	}
	if got := time.Duration(*finished.DurationMS) * time.Millisecond; finished.Status != status || got != duration {
		t.Errorf("%s: %s after %s, want %s after %s", id, finished.Status, got, status, duration)
	}
}

func twoShells() *graph.Definition {
	return &graph.Definition{ID: "pair", Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Edges: []graph.EdgeDefinition{},
		Nodes: map[string]graph.NodeDefinition{"fast": {Type: "shell"}, "slow": {Type: "shell"}}}
}

type blockingExecutor func(context.Context, string) error

func (f blockingExecutor) ExecuteNode(ctx context.Context, id string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	return nil, f(ctx, id)
}

func TestNodeDurationIsTheNodesOwnTime(t *testing.T) {
	p, log := newParallelRun("fast", "slow"), &failingLog{}
	p.options.Persist = log.persist
	p.start(t, context.Background(), twoShells(), blockingExecutor(func(_ context.Context, id string) error {
		p.block(id)
		return nil
	}))
	p.clock.advance(2 * time.Second)
	ended := p.clock.handClock.Now()
	p.clock.finish(t, p.releases["fast"])
	log.await(t, events.NodeFinished, "fast")
	p.clock.advance(5 * time.Second)
	close(p.releases["slow"])
	result := <-p.done
	wantNode(t, result, "fast", "succeeded", 2*time.Second)
	wantNode(t, result, "slow", "succeeded", 7*time.Second)
	// The timestamp is the moment of recording: when the node ended (ADR-0106).
	if _, at := nodeFinish(t, result, "fast"); !at.Equal(ended) {
		t.Errorf("fast recorded at %s", at)
	}
}

func TestCancelledNodeDurationEndsWhenItsWorkerReturns(t *testing.T) {
	p := newParallelRun("fast", "slow")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.start(t, ctx, twoShells(), blockingExecutor(func(_ context.Context, id string) error {
		p.block(id)
		if id == "fast" {
			return context.Canceled
		}
		return nil
	}))
	p.clock.advance(2 * time.Second)
	cancel()
	p.clock.finish(t, p.releases["fast"])
	p.clock.advance(5 * time.Second)
	close(p.releases["slow"])
	result := <-p.done
	wantNode(t, result, "fast", "cancelled", 2*time.Second)
	wantNode(t, result, "slow", "succeeded", 7*time.Second)
}

// rejectedWorkWithPeer is a loop node "work" whose attempts are all rejected and
// a peer in its batch that ends with peerErr.
func rejectedWorkWithPeer(p *parallelRun, peerErr error) (*graph.Definition, runtime.Executor) {
	def := loopDefinition(3)
	def.Nodes["peer"] = graph.NodeDefinition{Type: "shell"}
	executor := compose(newLoopAdapter())
	executor.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type == "gate" {
			return (gate.Executor{}).ExecuteNodeObserved(ctx, id, n, in, o)
		}
		p.block(id)
		if id == "peer" {
			return nil, nil, peerErr
		}
		rejected, err := graph.NewJSONValue(json.RawMessage(`{"ok":false}`))
		return map[string]graph.Value{"raw_metadata": rejected}, nil, err
	}
	return def, executor
}

// A retry that is given up because a sibling failed runs no further worker: the
// node ended when its last attempt returned.
func TestAbandonedRetryDurationEndsWithTheLastAttempt(t *testing.T) {
	p := newParallelRun("work", "peer")
	def, executor := rejectedWorkWithPeer(p, errors.New("peer failed"))
	p.start(t, context.Background(), def, executor)
	p.clock.advance(2 * time.Second)
	p.clock.finish(t, p.releases["work"])
	p.clock.advance(5 * time.Second)
	close(p.releases["peer"])
	result := <-p.done
	wantNode(t, result, "work", "cancelled", 2*time.Second)
	wantNode(t, result, "peer", "failed", 7*time.Second)
}

// A resumable run whose log fails between two attempts gives the retry up in
// the next round, before any worker: the wait for the peer is still not counted.
func TestUnloggedRetryDurationEndsWithTheLastAttempt(t *testing.T) {
	for name, lost := range map[string]struct {
		kind       events.Type
		occurrence int
	}{
		"end of attempt 1 not logged":   {events.AttemptFinished, 1},
		"start of attempt 2 not logged": {events.AttemptStarted, 2},
	} {
		t.Run(name, func(t *testing.T) {
			p := newParallelRun("work", "peer")
			seen := 0
			p.options.AcceptedValues = &keptValues{log: &failingLog{}}
			p.options.Persist = func(e events.Event) error {
				if e.Type == lost.kind {
					seen++
				}
				if seen >= lost.occurrence {
					return errLogClosed
				}
				return nil
			}
			def, executor := rejectedWorkWithPeer(p, nil)
			p.start(t, context.Background(), def, executor)
			p.clock.advance(2 * time.Second)
			p.clock.finish(t, p.releases["work"])
			p.clock.advance(5 * time.Second)
			close(p.releases["peer"])
			result := <-p.done
			if !errors.Is(result.PersistError, errLogClosed) {
				t.Fatalf("persist error %v", result.PersistError)
			}
			wantNode(t, result, "work", "failed", 2*time.Second)
			if lost.kind == events.AttemptStarted {
				wantAttempts(t, result, 2*time.Second, 0)
			}
			wantNode(t, result, "peer", "succeeded", 7*time.Second)
		})
	}
}
