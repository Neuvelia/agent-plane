package blastradius

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// A producer whose facts would read L1 (contained) with held permissions.
func heldProducer(change func(*Node)) Node {
	node := Node{ID: "n", Kind: KindAgent, Isolation: IsolationWorktree, AllowedPaths: []string{"src/"}, Permissions: &Permissions{},
		Evidence: &Evidence{ChangedFiles: []ChangedFile{{Path: "src/a.go", Provenance: ProvenanceObserved}}}}
	change(&node)
	return node
}

// roadmap: F3.9d-AC1, F3.9d-AC8
func TestPermissionRows(t *testing.T) {
	declared := Reason{Code: CodePermissionDeclared, NodeID: "n"}
	unknown := Reason{Code: CodePermissionUnknown, NodeID: "n"}
	missing := Reason{Code: CodeFactsMissing, NodeID: "n"}
	at := func(path string) Reason { return Reason{Code: CodeScopeViolation, NodeID: "n", Path: path} }
	cases := map[string]struct {
		change  func(*Node)
		level   Level
		reasons []Reason
	}{
		"held":                     {func(*Node) {}, L1, []Reason{{Code: CodeContained, NodeID: "n"}}},
		"network on":               {func(n *Node) { n.Permissions = &Permissions{Network: true, Unheld: true} }, L3, []Reason{declared}},
		"secrets":                  {func(n *Node) { n.Permissions = &Permissions{Secrets: true} }, L3, []Reason{declared}},
		"writes outside":           {func(n *Node) { n.Permissions = &Permissions{WritesOutsideWorkspace: true} }, L3, []Reason{declared}},
		"unheld":                   {func(n *Node) { n.Permissions = &Permissions{Unheld: true} }, L2, []Reason{unknown}},
		"violation in scope":       {func(n *Node) { n.OutOfScope = &OutOfScope{Paths: []string{"src/a.go"}} }, L3, []Reason{at("src/a.go")}},
		"violation without a path": {func(n *Node) { n.OutOfScope = &OutOfScope{} }, L3, []Reason{at("")}},
		"violation, no scope":      {func(n *Node) { n.AllowedPaths, n.OutOfScope = nil, &OutOfScope{Paths: []string{"x"}} }, L3, []Reason{at("x")}},
		"violation also observed": {func(n *Node) {
			n.AllowedPaths, n.OutOfScope = []string{"docs/"}, &OutOfScope{Paths: []string{"src/a.go"}}
		}, L3, []Reason{at("src/a.go")}},
		"violation, shell no evidence": {func(n *Node) { n.Kind, n.Evidence, n.OutOfScope = KindShell, nil, &OutOfScope{Paths: []string{"x"}} }, L3, []Reason{at("x")}},
		"unread scan":                  {func(n *Node) { n.Unobserved = true }, L2, []Reason{missing}},
		"unread scan, shared":          {func(n *Node) { n.Isolation, n.Unobserved = IsolationShared, true }, L2, []Reason{missing}},
		"abandoned network on": {func(n *Node) { n.Inherited = &Inherited{Permissions: &Permissions{Network: true}} }, L3,
			[]Reason{declared, {Code: CodeContained, NodeID: "n"}}},
		"abandoned unheld": {func(n *Node) { n.Inherited = &Inherited{Permissions: &Permissions{Unheld: true}} }, L2,
			[]Reason{unknown, {Code: CodeContained, NodeID: "n"}}},
		"abandoned held": {func(n *Node) { n.Inherited = &Inherited{Permissions: &Permissions{}} }, L1, []Reason{{Code: CodeContained, NodeID: "n"}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := Compute([]Node{heldProducer(tc.change)})
			if got.Level != tc.level || !reflect.DeepEqual(got.Reasons, tc.reasons) {
				t.Fatalf("result = %+v, want %s %+v", got, tc.level, tc.reasons)
			}
		})
	}
}

// An abandoned run adds no permission reason to a node that already reads at
// least L2 for them, so a graph without a policy records what it did before.
func TestAbandonedRunsAddNoPermissionReasonWithoutHeldPermissions(t *testing.T) {
	for name, node := range map[string]Node{
		"no record":  heldProducer(func(n *Node) { n.Permissions = nil }),
		"secret_env": heldProducer(func(n *Node) { n.Kind, n.SecretEnv = KindShell, []string{"T"} }),
	} {
		t.Run(name, func(t *testing.T) {
			want := Compute([]Node{node})
			node.Inherited = &Inherited{Permissions: &Permissions{Secrets: name == "secret_env", Unheld: true}}
			if got := Compute([]Node{node}); !reflect.DeepEqual(got, want) {
				t.Fatalf("result = %+v, want %+v", got, want)
			}
		})
	}
}

// The count of changes a violation left out reaches the result, so a long list
// does not read as complete.
// roadmap: F3.9d-AC1
func TestOmittedViolationPathsAreCounted(t *testing.T) {
	paths := make([]string, 64)
	for i := range paths {
		paths[i] = fmt.Sprintf("x/%03d", i)
	}
	got := Compute([]Node{{ID: "n", Kind: KindShell, OutOfScope: &OutOfScope{Paths: paths, Omitted: 136}}})
	if len(got.Reasons) != MaxReasons || got.OmittedReasons != 200-MaxReasons {
		t.Fatalf("%d reasons, %d omitted, want %d and %d", len(got.Reasons), got.OmittedReasons, MaxReasons, 200-MaxReasons)
	}
	got = Compute([]Node{{ID: "n", Kind: KindShell, Inherited: &Inherited{OutOfScope: &OutOfScope{Paths: []string{"b"}, Omitted: 1}}}})
	if got.OmittedReasons != 1 {
		t.Fatalf("omitted = %d, want 1", got.OmittedReasons)
	}
}

// A violation without a path keeps its own finding beside one with a path.
// roadmap: F3.9d-AC1
func TestPathlessViolationSurvivesBesideAPath(t *testing.T) {
	recorded := &OutOfScope{Paths: []string{"a"}, Pathless: true}
	for name, node := range map[string]Node{
		"own":       {ID: "n", Kind: KindShell, OutOfScope: recorded},
		"abandoned": {ID: "n", Kind: KindShell, Inherited: &Inherited{OutOfScope: recorded}},
	} {
		got := Compute([]Node{node})
		for _, path := range []string{"", "a"} {
			if !slices.Contains(got.Reasons, Reason{Code: CodeScopeViolation, NodeID: "n", Path: path}) {
				t.Errorf("%s: no finding with path %q in %+v", name, path, got.Reasons)
			}
		}
	}
}

// The node's own violation does not hide what the rows say about the changes
// of its abandoned runs.
// roadmap: F3.9d-AC7
func TestOwnViolationDoesNotHideAbandonedFacts(t *testing.T) {
	node := heldProducer(func(n *Node) {
		n.OutOfScope = &OutOfScope{Paths: []string{"x"}}
		n.Inherited = &Inherited{Incomplete: true}
	})
	got := Compute([]Node{node})
	if want := (Reason{Code: CodeFactsMissing, NodeID: "n"}); !slices.Contains(got.Reasons, want) {
		t.Fatalf("reasons = %+v, want also %+v", got.Reasons, want)
	}
}
