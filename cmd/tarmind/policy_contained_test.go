package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// An isolated Agent's paths.write through the built command (F3.9a T7): real
// Git, the composed workspace manager and a scripted agent CLI.

// restrictWrites adds paths.write to each unit of the isolation fixture: a may
// write its own file, b may not.
func restrictWrites(t *testing.T, f isolationFixture) {
	t.Helper()
	data, err := os.ReadFile(f.graphPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for unit, pattern := range map[string]string{"A": "a.txt", "B": "src/**"} {
		text = strings.Replace(text, "task: UNIT_"+unit+",", "task: UNIT_"+unit+", policy: {paths: {write: ["+quote(pattern)+"]}},", 1)
	}
	if err := os.WriteFile(f.graphPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Criterion 11 over the command path: unit b leaves its patterns, so it ends
// policy_blocked and only unit a is on the integration ref. Audit mode, the
// default, records the same write and integrates both.
//
// roadmap: F3.9-AC1
func TestCLIIsolatedAgentPathsWriteIsHeldAtIntegration(t *testing.T) {
	binary := buildGoldenBinary(t)
	for mode, integrated := range map[string]string{"enforce": "a.txt", "audit": "a.txt\nb.txt"} {
		t.Run(mode, func(t *testing.T) {
			f := newIsolationFixture(t, false)
			restrictWrites(t, f)
			stdout, stderr, exit := runGolden(t, binary, f.args("--policy-mode", mode, "--json")...)
			var document struct {
				isolationJSON
				Events []events.Event `json:"events"`
			}
			if err := json.Unmarshal(stdout, &document); err != nil {
				t.Fatal(err, string(stdout), string(stderr))
			}
			ref := document.Isolation.IntegratedRef
			if got := isolationGit(t, f.source, "diff", "--name-only", "HEAD", ref); got != integrated {
				t.Fatalf("integrated = %q, want %q\n%s", got, integrated, stderr)
			}
			var violations []events.PolicyViolationPayload
			var blocked []string
			for _, e := range document.Events {
				switch p := e.Payload.(type) {
				case events.PolicyViolationPayload:
					violations = append(violations, p)
				case events.NodeFinishedPayload:
					if p.FailureKind == string(run.FailurePolicyBlocked) {
						blocked = append(blocked, e.NodeID)
					}
				}
			}
			if len(violations) != 1 || violations[0].Reason != events.PolicyReasonOutOfScopeWrite || !slices.Equal(violations[0].Evidence, []string{"b.txt"}) {
				t.Fatalf("violations = %+v\n%s", violations, stderr)
			}
			if mode == "audit" {
				if exit != exitOK || violations[0].Outcome != events.PolicyOutcomeRecorded || len(blocked) != 0 {
					t.Fatalf("exit %d outcome %s blocked %v", exit, violations[0].Outcome, blocked)
				}
				return
			}
			if exit != exitRun || violations[0].Outcome != events.PolicyOutcomeBlocked || !slices.Equal(blocked, []string{"b"}) {
				t.Fatalf("exit %d outcome %s blocked %v", exit, violations[0].Outcome, blocked)
			}
		})
	}
}

// The composed manager hands a unit's rules on to the worktree manager: a
// wrapper that dropped them would integrate what the runtime meant to refuse.
func TestComposedWorkspaceManagerKeepsTheRulesOfAUnit(t *testing.T) {
	f := newIsolationFixture(t, false)
	ctx := context.Background()
	manager := (&gitWorkspaces{root: f.root}).ForNode("a")
	source, err := manager.Preflight(ctx, f.source)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := manager.Create(ctx, source, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace.Path(), "stray.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	delivered, err := manager.Delivered(ctx, workspace)
	if err != nil || !slices.Equal(delivered, []string{"stray.txt"}) {
		t.Fatalf("delivered = %q %v", delivered, err)
	}
	unitRef, _ := manager.UnitRef("run", "a")
	tipRef, _ := manager.IntegratedRef("run")
	snapshot, err := manager.Snapshot(ctx, workspace, unitRef)
	if err != nil {
		t.Fatal(err)
	}
	result, err := manager.Integrate(ctx, source, tipRef, "", runtime.IntegrationUnit{Commit: snapshot.Commit, Rules: &scope.Rules{}})
	if err != nil || !slices.Equal(result.OutOfScope, []string{"stray.txt"}) {
		t.Fatalf("result = %+v %v", result, err)
	}
	if err := manager.Remove(ctx, workspace); err != nil {
		t.Fatal(err)
	}
}

// Criterion A19 in a shared workspace: audit mode records the same write when
// no unit is isolated, and the run succeeds.
//
// roadmap: F3.9-AC14
func TestCLIAuditSharedWorkspaceAgentPathsWriteIsRecorded(t *testing.T) {
	binary := buildGoldenBinary(t)
	f := newIsolationFixture(t, false)
	restrictWrites(t, f)
	data, err := os.ReadFile(f.graphPath)
	if err != nil {
		t.Fatal(err)
	}
	shared := strings.ReplaceAll(string(data), ", isolation: worktree", "")
	if err := os.WriteFile(f.graphPath, []byte(shared), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, exit := runGolden(t, binary, f.args("--policy-mode", "audit", "--json")...)
	var document struct {
		Events []events.Event `json:"events"`
	}
	if err := json.Unmarshal(stdout, &document); err != nil {
		t.Fatal(err, string(stdout), string(stderr))
	}
	var recorded []string
	for _, e := range document.Events {
		if p, ok := e.Payload.(events.PolicyViolationPayload); ok {
			recorded = append(recorded, e.NodeID+" "+string(p.Reason)+" "+string(p.Outcome)+" "+strings.Join(p.Evidence, ","))
		}
	}
	want := []string{"b " + string(events.PolicyReasonOutOfScopeWrite) + " " + string(events.PolicyOutcomeRecorded) + " b.txt"}
	if exit != exitOK || !slices.Equal(recorded, want) {
		t.Fatalf("exit %d violations %q, want %q\n%s", exit, recorded, want, stderr)
	}
}
