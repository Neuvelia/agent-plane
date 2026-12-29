package resume

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// sharedGraph has one node per name, allowed to change the folder of its name,
// all in one workspace.
func sharedGraph(nodes ...string) *graph.Definition {
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{}}
	for _, id := range nodes {
		definition.Nodes[id] = graph.NodeDefinition{Config: graph.NodeConfig{"workspace": "w", "allowed_paths": []string{id + "/"}}}
	}
	return definition
}

// redAt appends a red scope check of node that observed against head.
func (l *logBuilder) redAt(node, head string, paths ...string) *logBuilder {
	l.scopeCheck(node, node+"1", events.CheckRed, paths...).at(head)
	check := l.events[len(l.events)-1].Payload.(events.GateCheckPayload)
	details := *check.ChangedFiles
	details.AllowedPaths = []string{node + "/"}
	check.ChangedFiles = &details
	l.events[len(l.events)-1].Payload = check
	return l
}

func (l *logBuilder) accept(node string) *logBuilder {
	return l.add(node, node+"1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
}

// baselinesByNode is the commit each retried node compares path with.
func baselinesByNode(entries []RetryLeftover, path string) map[string]string {
	byNode := map[string][]RetryLeftover{}
	for _, entry := range entries {
		byNode[entry.NodeID] = append(byNode[entry.NodeID], entry)
	}
	heads := map[string]string{}
	for id, own := range byNode {
		if slices.ContainsFunc(own, func(e RetryLeftover) bool { return covers(e, path) }) {
			heads[id] = retriedLeftovers{nodeID: id, entries: own}.baselineOf(path)
		}
	}
	return heads
}

// The workspace cannot equal two baselines: the check of one retried node counts
// for the other although an accepted node run lies between them.
func TestRetriedNodesCompareAPathWithOneBaseline(t *testing.T) {
	l := newLog().redAt("a", baseHead, "lib/x").accept("b").redAt("c", laterHead, "lib/x")
	// b may have changed lib/x when it is allowed to.
	definition := sharedGraph("a", "b", "c")
	definition.Nodes["b"].Config["allowed_paths"] = []string{"lib/"}
	entries, err := RetryLeftovers(l.events, definition, []string{"a", "c"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": baseHead, "c": baseHead}
	if got := baselinesByNode(entries, "lib/x"); !reflect.DeepEqual(got, want) {
		t.Fatalf("baselines = %v, want %v", got, want)
	}
}

// randomHistory is a log of red scope checks and acceptances of nodes, every
// check with its own baseline commit.
func randomHistory(random *rand.Rand, nodes, paths []string) *logBuilder {
	l := newLog()
	for step := range 2 + random.IntN(8) {
		node := nodes[random.IntN(len(nodes))]
		if random.IntN(3) == 0 {
			l.accept(node)
			continue
		}
		named := []string{}
		for _, path := range paths[:len(paths)-1] {
			if random.IntN(3) == 0 && !strings.HasPrefix(path, node+"/") {
				named = append(named, path)
			}
		}
		l.redAt(node, fmt.Sprintf("%040d", step), named...)
		l.events[len(l.events)-1].NodeRunID = events.NodeRunID(fmt.Sprintf("%s%d", node, step))
		if random.IntN(3) == 0 {
			l.omitted()
		}
	}
	return l
}

// Whatever set of nodes is retried, one path never gets two baselines.
func TestRetriedNodesNeverDisagreeOnABaseline(t *testing.T) {
	nodes := []string{"a", "b", "c"}
	// No check names the last path.
	paths := []string{"a/x", "b/x", "c/x", "y", "z"}
	definition := sharedGraph(nodes...)
	random := rand.New(rand.NewPCG(1, 2))
	for history := range 5000 {
		l := randomHistory(random, nodes, paths)
		retry := []string{}
		for _, node := range nodes {
			if random.IntN(3) > 0 {
				retry = append(retry, node)
			}
		}
		entries, err := RetryLeftovers(l.events, definition, retry)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			heads := map[string]bool{}
			for _, head := range baselinesByNode(entries, path) {
				heads[head] = true
			}
			if len(heads) > 1 {
				t.Fatalf("history %d, retry %v, path %s: %v", history, retry, path, baselinesByNode(entries, path))
			}
		}
	}
}
