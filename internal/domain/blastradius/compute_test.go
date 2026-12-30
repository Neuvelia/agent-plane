package blastradius

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func observed(paths ...string) *Evidence {
	evidence := &Evidence{ChangedFiles: []ChangedFile{}}
	for _, path := range paths {
		evidence.ChangedFiles = append(evidence.ChangedFiles, ChangedFile{Path: path, Provenance: ProvenanceObserved})
	}
	return evidence
}

// fakePermissions stands in for F3.9 declarations until T5 wires them.
func fakePermissions() *Permissions { return &Permissions{} }

func agent(id string) Node {
	return Node{ID: id, Kind: KindAgent, AllowedPaths: []string{"src/"}, Evidence: observed(), Permissions: fakePermissions()}
}

func reason(code Code, nodeID string) Reason { return Reason{Code: code, NodeID: nodeID} }

// roadmap: F3.9d-AC1
func TestBlastRadiusLevelTable(t *testing.T) {
	withNode := func(edit func(*Node)) Node {
		node := agent("a")
		edit(&node)
		return node
	}
	cases := []struct {
		name string
		node Node
		want Level
		code Code
	}{
		{"L3 observed path outside declared scope", withNode(func(n *Node) { n.Evidence = observed("src/a.go", "etc/b") }), L3, CodeScopeViolation},
		{"L3 scope check allowed paths win over agent allowed_paths", withNode(func(n *Node) {
			n.ScopeCheck = &ScopeCheck{AllowedPaths: []string{"docs/"}, Ran: true}
			n.Evidence = observed("src/a.go")
		}), L3, CodeScopeViolation},
		{"L3 observed changes with no declared scope", withNode(func(n *Node) { n.AllowedPaths = nil; n.Evidence = observed("src/a.go") }), L3, CodeScopeUndeclared},
		{"L3 shell observed changes without a scope check", Node{ID: "a", Kind: KindShell, Evidence: observed("x"), Permissions: fakePermissions()}, L3, CodeScopeUndeclared},
		{"L3 shell secret_env", Node{ID: "a", Kind: KindShell, SecretEnv: []string{"TOKEN"}}, L3, CodeSecretAssigned},
		// roadmap: F3.8-AC5
		{"L3 agent secret_env", Node{ID: "a", Kind: KindAgent, SecretEnv: []string{"LOGIN_KEY"}}, L3, CodeSecretAssigned},
		{"L3 agent environment_refs", withNode(func(n *Node) { n.EnvironmentRefs = []string{"OPENAI_API_KEY"} }), L3, CodeEnvironmentRef},
		{"L3 F3.9 declares network", withNode(func(n *Node) { n.Permissions = &Permissions{Network: true} }), L3, CodePermissionDeclared},
		{"L3 F3.9 declares secrets", withNode(func(n *Node) { n.Permissions = &Permissions{Secrets: true} }), L3, CodePermissionDeclared},
		{"L3 F3.9 declares writes outside the workspace", withNode(func(n *Node) { n.Permissions = &Permissions{WritesOutsideWorkspace: true} }), L3, CodePermissionDeclared},
		{"L2 in-scope changes in the shared workspace", withNode(func(n *Node) { n.Evidence = observed("src/a.go") }), L2, CodeWritesInScope},
		{"L2 shell without node_evidence", Node{ID: "a", Kind: KindShell, Permissions: fakePermissions()}, L2, CodeFactsMissing},
		{"L2 agent without node_evidence", withNode(func(n *Node) { n.Evidence = nil }), L2, CodeFactsMissing},
		{"L2 scope check that could not run", withNode(func(n *Node) { n.ScopeCheck = &ScopeCheck{AllowedPaths: []string{"src/"}} }), L2, CodeFactsMissing},
		{"L2 an attempt without node_evidence beside in-scope changes", withNode(func(n *Node) {
			n.Evidence = observed("src/a.go")
			n.Evidence.Incomplete = true
		}), L2, CodeFactsMissing},
		{"L2 in-scope changes beside a scope check that could not run", withNode(func(n *Node) {
			n.Evidence = observed("src/a.go")
			n.ScopeCheck = &ScopeCheck{AllowedPaths: []string{"src/"}}
		}), L2, CodeFactsMissing},
		{"L2 an attempt without node_evidence in a worktree", withNode(func(n *Node) {
			n.Isolation = IsolationWorktree
			n.Evidence = observed("src/a.go")
			n.Evidence.Incomplete = true
		}), L2, CodeFactsMissing},
		{"L2 test_command gate", Node{ID: "a", Kind: KindCommandGate}, L2, CodeFactsMissing},
		{"L2 agent without F3.9 data", withNode(func(n *Node) { n.Permissions = nil }), L2, CodePermissionUnknown},
		{"L2 shell without F3.9 data", Node{ID: "a", Kind: KindShell, Evidence: observed()}, L2, CodePermissionUnknown},
		{"L2 isolation outside the closed set counts as shared", withNode(func(n *Node) {
			n.Isolation = Isolation(99)
			n.Evidence = observed("src/a.go")
		}), L2, CodeWritesInScope},
		{"L1 in-scope changes inside a worktree with F3.9 data", withNode(func(n *Node) {
			n.Isolation = IsolationWorktree
			n.Evidence = observed("src/a.go")
		}), L1, CodeContained},
		{"L1 observed empty change list with F3.9 data", agent("a"), L1, CodeReadOnly},
		{"L1 shell observed empty change list with F3.9 data", Node{ID: "a", Kind: KindShell, Evidence: observed(), Permissions: fakePermissions()}, L1, CodeReadOnly},
		{"L1 human node", Node{ID: "a", Kind: KindHuman}, L1, CodeReadOnly},
		{"L1 read-only gate", Node{ID: "a", Kind: KindReadOnlyGate}, L1, CodeReadOnly},
		{"L3 unknown kind fails closed", Node{ID: "a"}, L3, CodeComputationFailed},
		{"L3 unknown provenance fails closed", withNode(func(n *Node) {
			n.Evidence = &Evidence{ChangedFiles: []ChangedFile{{Path: "src/a.go", Provenance: "guessed"}}}
		}), L3, CodeComputationFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Compute([]Node{tc.node})
			if got.Level != tc.want || len(got.Reasons) == 0 || got.Reasons[0].Code != tc.code || got.Reasons[0].NodeID != "a" {
				t.Fatalf("Compute = %+v, want %s %s on node a", got, tc.want, tc.code)
			}
		})
	}
}

// roadmap: F3.9d-AC1
func TestBlastRadiusProducerNeedsF39DataForL1(t *testing.T) {
	for _, kind := range []Kind{KindAgent, KindShell} {
		for _, isolation := range []Isolation{IsolationShared, IsolationWorktree} {
			for _, evidence := range []*Evidence{nil, observed(), observed("src/a.go")} {
				node := Node{ID: "p", Kind: kind, Isolation: isolation, AllowedPaths: []string{"src/"}, Evidence: evidence}
				if kind == KindShell {
					node.ScopeCheck = &ScopeCheck{AllowedPaths: []string{"src/"}, Ran: true}
				}
				if got := Compute([]Node{node}); got.Level < L2 {
					t.Errorf("kind %d isolation %d evidence %v: level %s without F3.9 data, want at least L2", kind, isolation, evidence, got.Level)
				}
			}
		}
	}
}

// roadmap: F3.9d-AC1
func TestBlastRadiusRequestLevelIsMaximumOverCoveredNodes(t *testing.T) {
	gate := Node{ID: "gate", Kind: KindReadOnlyGate}
	producer := agent("agent")
	producer.Evidence = observed("src/a.go", "outside.txt")
	got := Compute([]Node{gate, producer, {ID: "approve", Kind: KindHuman}})
	want := Result{Level: L3, Reasons: []Reason{
		{Code: CodeScopeViolation, NodeID: "agent", Path: "outside.txt"},
		reason(CodeReadOnly, "approve"),
		reason(CodeReadOnly, "gate"),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Compute = %+v, want %+v", got, want)
	}
}

// roadmap: F3.9d-AC1
func TestBlastRadiusWithoutCoveredNodesIsL1(t *testing.T) {
	if got := Compute(nil); got.Level != L1 || len(got.Reasons) != 0 || got.OmittedReasons != 0 {
		t.Fatalf("Compute(nil) = %+v, want L1 with no reasons", got)
	}
}

// roadmap: F3.9d-AC2
func TestBlastRadiusIgnoresModelClaims(t *testing.T) {
	base := agent("a")
	base.Isolation = IsolationWorktree
	base.Evidence = observed("src/a.go")
	want := Compute([]Node{base})
	claims := [][]ChangedFile{
		{{Path: "README.md", Provenance: ProvenanceReported}},
		{{Path: "/etc/passwd", Provenance: ProvenanceReported}},
		{{Path: "src/a.go", Provenance: ProvenanceReported}},
	}
	for _, claim := range claims {
		node := base
		node.Evidence = &Evidence{ChangedFiles: append(claim, base.Evidence.ChangedFiles...)}
		if got := Compute([]Node{node}); !reflect.DeepEqual(got, want) {
			t.Errorf("reported claim %v changed the result: %+v, want %+v", claim, got, want)
		}
	}
	quiet := agent("a")
	quiet.Evidence = &Evidence{ChangedFiles: []ChangedFile{{Path: "outside.txt", Provenance: ProvenanceReported}}}
	if got := Compute([]Node{quiet}); got.Level != L1 || got.Reasons[0].Code != CodeReadOnly {
		t.Errorf("a reported out-of-scope claim alone raised the level: %+v", got)
	}
}

// roadmap: F3.9d-AC2
func TestBlastRadiusIgnoresReportedFiles(t *testing.T) {
	node := agent("a")
	node.Evidence = &Evidence{ChangedFiles: []ChangedFile{
		{Path: "src/a.go", Provenance: ProvenanceReported},
		{Path: "src/b.go", Provenance: ProvenanceReported},
		{Path: "secrets/key.pem", Provenance: ProvenanceObserved},
	}}
	want := Result{Level: L3, Reasons: []Reason{{Code: CodeScopeViolation, NodeID: "a", Path: "secrets/key.pem"}}}
	if got := Compute([]Node{node}); !reflect.DeepEqual(got, want) {
		t.Fatalf("Compute = %+v, want %+v", got, want)
	}
}

func TestBlastRadiusBoundsReasons(t *testing.T) {
	node := agent("a")
	node.Evidence = observed()
	for i := range MaxReasons + 3 {
		node.Evidence.ChangedFiles = append(node.Evidence.ChangedFiles, ChangedFile{Path: fmt.Sprintf("out/%02d", i), Provenance: ProvenanceObserved})
	}
	got := Compute([]Node{node, {ID: "h", Kind: KindHuman}})
	if got.Level != L3 || len(got.Reasons) != MaxReasons || got.OmittedReasons != 4 {
		t.Fatalf("Compute = level %s, %d reasons, %d omitted; want L3, %d, 4", got.Level, len(got.Reasons), got.OmittedReasons, MaxReasons)
	}
	if got.Reasons[0].Path != "out/00" || got.Reasons[MaxReasons-1].Path != "out/07" {
		t.Fatalf("reasons not ordered by path: %+v", got.Reasons)
	}
}

func TestBlastRadiusTruncatesPaths(t *testing.T) {
	node := agent("a")
	long := "out/" + strings.Repeat("é", MaxPathBytes)
	node.Evidence = observed(long)
	path := Compute([]Node{node}).Reasons[0].Path
	if len(path) > MaxPathBytes || !strings.HasPrefix(long, path) || !strings.HasSuffix(path, "é") {
		t.Fatalf("path not truncated on a rune boundary within %d bytes: %d bytes", MaxPathBytes, len(path))
	}
}

func TestLevelString(t *testing.T) {
	for level, want := range map[Level]string{L1: "L1", L2: "L2", L3: "L3", 0: "", 4: ""} {
		if got := level.String(); got != want {
			t.Errorf("Level(%d).String() = %q, want %q", int(level), got, want)
		}
	}
}
