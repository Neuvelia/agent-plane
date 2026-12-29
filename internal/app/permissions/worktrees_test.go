package permissions

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func shellNodesIn(directories int) *graph.Definition {
	nodes := map[string]graph.NodeDefinition{}
	for i := range directories {
		nodes[fmt.Sprintf("n%d", i)] = graph.NodeDefinition{Type: "shell", Config: map[string]any{"cwd": fmt.Sprintf("/d%d", i)}}
	}
	return &graph.Definition{ID: "g", Nodes: nodes}
}

// meeting answers true once workTreeWorkers probes are in flight together.
type meeting struct {
	arrived chan struct{}
	all     chan struct{}
	running *atomic.Int32
	most    *atomic.Int32
}

func (m meeting) WorkTreeRoot(ctx context.Context, _ string) bool {
	now := m.running.Add(1)
	defer m.running.Add(-1)
	for seen := m.most.Load(); now > seen && !m.most.CompareAndSwap(seen, now); seen = m.most.Load() {
	}
	m.arrived <- struct{}{}
	select {
	case <-m.all:
		return true
	case <-ctx.Done():
		return false
	}
}

func TestWorkTreesAreAskedAFixedNumberAtATime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prober := meeting{arrived: make(chan struct{}, 12), all: make(chan struct{}), running: &atomic.Int32{}, most: &atomic.Int32{}}
	go func() {
		for range workTreeWorkers {
			<-prober.arrived
		}
		close(prober.all)
	}()
	observed := ObserveWorkTrees(ctx, shellNodesIn(12), prober)
	if ctx.Err() != nil || len(observed) != 12 || !observed["n0"] || prober.most.Load() != workTreeWorkers {
		t.Fatalf("observed %v, at most %d at once, %v", observed, prober.most.Load(), ctx.Err())
	}
}

type everyRoot struct{ asked *atomic.Int32 }

func (e everyRoot) WorkTreeRoot(context.Context, string) bool {
	e.asked.Add(1)
	return true
}

func TestWorkTreesNotReachedInTimeAreNotObserved(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	prober := everyRoot{asked: &atomic.Int32{}}
	definition := shellNodesIn(2)
	definition.Nodes["isolated"] = graph.NodeDefinition{Type: "shell", Config: map[string]any{"isolation": "worktree"}}
	observed := ObserveWorkTrees(ctx, definition, prober)
	if observed["n0"] || observed["n1"] || !observed["isolated"] || prober.asked.Load() != 0 {
		t.Fatalf("observed %v after %d probes", observed, prober.asked.Load())
	}
}
