package blastradius

import (
	"reflect"
	"testing"
)

// coveredFacts returns the facts of the nodes covered by human, as the caller
// (T3) will look them up.
func coveredFacts(deps Dependencies, human string, facts map[string]Node) []Node {
	humans := map[string]bool{}
	for id, node := range facts {
		if node.Kind == KindHuman {
			humans[id] = true
		}
	}
	var nodes []Node
	for _, id := range deps.Covered(human, humans) {
		nodes = append(nodes, facts[id])
	}
	return nodes
}

// roadmap: F3.9d-AC1
func TestBlastRadiusChainsSurfaceTheProducer(t *testing.T) {
	producer := agent("agent")
	producer.Evidence = observed("src/a.go", "outside/b.go")
	middles := map[string]Node{
		"agent -> gate -> human":  {ID: "check", Kind: KindReadOnlyGate},
		"agent -> shell -> human": {ID: "check", Kind: KindShell, Evidence: observed(), Permissions: fakePermissions()},
	}
	for name, middle := range middles {
		t.Run(name, func(t *testing.T) {
			deps := Dependencies{"approve": {"check"}, "check": {"agent"}}
			facts := map[string]Node{"agent": producer, "check": middle, "approve": {ID: "approve", Kind: KindHuman}}
			got := Compute(coveredFacts(deps, "approve", facts))
			if got.Level != L3 || got.Reasons[0] != (Reason{Code: CodeScopeViolation, NodeID: "agent", Path: "outside/b.go"}) {
				t.Fatalf("Compute = %+v, want L3 scope_violation on agent with its path", got)
			}
		})
	}
}

// roadmap: F3.9d-AC1
func TestCoveredStopsAtAnEarlierHumanNode(t *testing.T) {
	deps := Dependencies{
		"second":  {"first", "shell"},
		"first":   {"agent"},
		"shell":   {"fetch"},
		"agent":   {"fetch"},
		"fetch":   nil,
		"unused":  {"agent"},
		"another": {"second"},
	}
	humans := map[string]bool{"first": true, "second": true}
	got := deps.Covered("second", humans)
	want := []string{"fetch", "first", "shell"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Covered = %v, want %v (agent is behind first)", got, want)
	}
}

// roadmap: F3.9d-AC1
func TestCoveredIncludesANodeReachableAroundAnEarlierHuman(t *testing.T) {
	deps := Dependencies{"second": {"first", "agent"}, "first": {"agent"}}
	got := deps.Covered("second", map[string]bool{"first": true, "second": true})
	if want := []string{"agent", "first"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Covered = %v, want %v", got, want)
	}
}

func TestCoveredTerminatesOnACycle(t *testing.T) {
	deps := Dependencies{"human": {"a"}, "a": {"b"}, "b": {"a", "human"}}
	if got, want := deps.Covered("human", map[string]bool{"human": true}), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Covered = %v, want %v", got, want)
	}
}
