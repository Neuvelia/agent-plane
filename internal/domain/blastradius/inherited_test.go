package blastradius

import (
	"slices"
	"testing"
)

// tableNodes is every combination of the facts the FR1 table reads.
func tableNodes() []Node {
	evidence := func(paths ...string) *Evidence {
		e := &Evidence{}
		for _, path := range paths {
			e.ChangedFiles = append(e.ChangedFiles, ChangedFile{Path: path, Provenance: ProvenanceObserved})
		}
		return e
	}
	nodes := []Node{{ID: "n"}}
	for _, kind := range []Kind{KindAgent, KindShell, KindHuman, KindReadOnlyGate, KindCommandGate} {
		nodes = append(nodes, Node{ID: "n", Kind: kind})
	}
	vary := func(apply ...func(*Node)) {
		grown := []Node{}
		for _, node := range nodes {
			for _, change := range apply {
				copied := node
				change(&copied)
				grown = append(grown, copied)
			}
		}
		nodes = grown
	}
	vary(func(*Node) {}, func(n *Node) { n.Isolation = IsolationWorktree })
	vary(func(*Node) {}, func(n *Node) { n.AllowedPaths = []string{"src/"} })
	vary(func(*Node) {}, func(n *Node) { n.Evidence = evidence() }, func(n *Node) { n.Evidence = evidence("src/a.go") }, func(n *Node) { n.Evidence = evidence("out.go") })
	vary(func(*Node) {}, func(n *Node) { n.ScopeCheck = &ScopeCheck{AllowedPaths: []string{"src/"}, Ran: true} }, func(n *Node) { n.ScopeCheck = &ScopeCheck{} })
	vary(func(*Node) {}, func(n *Node) { n.Permissions = &Permissions{} }, func(n *Node) { n.Permissions = &Permissions{Unheld: true} }, func(n *Node) { n.OutOfScope = &OutOfScope{} }, func(n *Node) { n.SecretEnv = []string{"token"} })
	return nodes
}

func inheritances() []Inherited {
	return []Inherited{
		{}, {ChangedFiles: []string{"src/a.go"}}, {ChangedFiles: []string{"out.go"}},
		{Incomplete: true}, {Incomplete: true, ChangedFiles: []string{"src/a.go"}},
		{OutOfScope: &OutOfScope{}}, {OutOfScope: &OutOfScope{Paths: []string{"out.go"}, Pathless: true, Omitted: 2}},
		{Permissions: &Permissions{Unheld: true}}, {Permissions: &Permissions{Network: true}},
	}
}

// Inherited facts only raise the level and never stand in for a fact the node
// lacks (F3.3-Q14).
func TestInheritedFactsNeverLowerTheLevel(t *testing.T) {
	for _, node := range tableNodes() {
		without := Compute([]Node{node})
		for _, inherited := range inheritances() {
			node.Inherited = &inherited
			with := Compute([]Node{node})
			if with.Level < without.Level {
				t.Fatalf("level fell from %s to %s for %+v with %+v", without.Level, with.Level, node, inherited)
			}
			for _, reason := range without.Reasons {
				if reason.Code != CodeReadOnly && !slices.Contains(with.Reasons, reason) {
					t.Fatalf("reason %+v disappeared for %+v with %+v", reason, node, inherited)
				}
			}
		}
	}
}

func TestInheritedChangeOutsideTheScopeIsAViolation(t *testing.T) {
	node := Node{ID: "n", Kind: KindAgent, AllowedPaths: []string{"src/"}, Evidence: &Evidence{}, Permissions: &Permissions{}}
	node.Inherited = &Inherited{ChangedFiles: []string{"out.go"}, OutOfScope: &OutOfScope{Paths: []string{"out.go"}}}
	got := Compute([]Node{node})
	want := []Reason{{Code: CodeScopeViolation, NodeID: "n", Path: "out.go"}}
	if got.Level != L3 || !slices.Equal(got.Reasons, want) {
		t.Fatalf("result = %+v, want L3 %+v", got, want)
	}
}

func TestInheritedViolationWithoutPathsIsStillL3(t *testing.T) {
	node := Node{ID: "n", Kind: KindShell, Evidence: &Evidence{}, Inherited: &Inherited{OutOfScope: &OutOfScope{}}}
	got := Compute([]Node{node})
	if want := (Reason{Code: CodeScopeViolation, NodeID: "n"}); got.Level != L3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("result = %+v, want L3 with %+v", got, want)
	}
}

func TestInheritedIncompleteFactsAreMissingFacts(t *testing.T) {
	node := Node{ID: "n", Kind: KindAgent, AllowedPaths: []string{"src/"}, Evidence: &Evidence{}, Permissions: &Permissions{}}
	node.Inherited = &Inherited{ChangedFiles: []string{"src/a.go"}, Incomplete: true}
	got := Compute([]Node{node})
	want := []Reason{{Code: CodeFactsMissing, NodeID: "n"}}
	if got.Level != L2 || !slices.Equal(got.Reasons, want) {
		t.Fatalf("result = %+v, want L2 %+v", got, want)
	}
}

// A retried node with network: on whose own findings are scope violations keeps
// the reason for the network an abandoned run recorded, beside them.
//
// roadmap: F3.9d-AC9
func TestInheritedNetworkOnStaysBesideAScopeViolation(t *testing.T) {
	network := Permissions{Network: true, Unheld: true}
	node := Node{ID: "n", Kind: KindShell, Permissions: &network,
		OutOfScope: &OutOfScope{Paths: []string{"out.go"}},
		Inherited:  &Inherited{Permissions: &network}}
	got := Compute([]Node{node})
	want := []Reason{{Code: CodePermissionDeclared, NodeID: "n"}, {Code: CodeScopeViolation, NodeID: "n", Path: "out.go"}}
	if got.Level != L3 || !slices.Equal(got.Reasons, want) {
		t.Fatalf("result = %+v, want L3 %+v", got, want)
	}
}
