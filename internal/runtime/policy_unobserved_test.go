package runtime_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A scan window that could not be read (owner decision 1 = A on #448,
// ADR-0086), with a fake scanner standing in for the Git window.

func unreadableWindow() *fakeScanner {
	return &fakeScanner{scanErr: fmt.Errorf("scan: %w", secrets.ErrUnobservable)}
}

// requireUnobservedSecretCheck asserts that the F3.8 check of a granted node
// stays what it was before the decision: green, secret_scan_unobserved.
func requireUnobservedSecretCheck(t *testing.T, all []events.Event, id string) {
	t.Helper()
	checks := checksOf(all, id, events.CheckSecretInWorkspace)
	if len(checks) != 1 || checks[0].Verdict != events.CheckGreen || checks[0].Reason != "secret_scan_unobserved" {
		t.Fatalf("%s secret checks = %+v, want one green secret_scan_unobserved", id, checks)
	}
}

// Requirement 10 (fail closed): in enforce mode a granted node whose window
// cannot be read is blocked: a blocked policy_violation (secrets,
// scan_unobserved), a red execution_policy Check Result, failure kind
// policy_blocked and no accepted output. The secret check itself stays green
// secret_scan_unobserved. Every way the window can stay unread blocks: Begin
// or Scan without Git evidence, a failing scanner and no scanner at all. A
// clean window in the same graph blocks nothing.
//
// roadmap: F3.9-AC12
func TestEnforceUnobservedScanBlocksNode(t *testing.T) {
	cases := []struct {
		name    string
		scanner runtime.WorkspaceScanner
	}{
		{"scan has no git evidence", unreadableWindow()},
		{"begin has no git evidence", &fakeScanner{beginErr: fmt.Errorf("begin: %w", secrets.ErrUnobservable)}},
		{"scanner fails", &fakeScanner{scanErr: errors.New("disk on fire")}},
		{"no scanner configured", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runWorkspace(t, workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a")), &recordingExecutor{}, tc.scanner, nil)
			requireBlocked(t, got.result, got.events, "a", events.PolicyPermissionSecrets, events.PolicyReasonScanUnobserved)
			requireUnobservedSecretCheck(t, got.events, "a")
			if violation := violationsOf(got.events, "a")[0]; len(violation.Evidence) != 0 || violation.Omitted != 0 {
				t.Fatalf("evidence = %q (+%d), want none: no path was observed", violation.Evidence, violation.Omitted)
			}
			order := []int{
				got.indexOf(events.GateCheck, func(e events.Event) bool {
					return e.Payload.(events.GateCheckPayload).Kind == events.CheckSecretInWorkspace
				}),
				got.indexOf(events.PolicyViolation, func(events.Event) bool { return true }),
				got.indexOf(events.GateCheck, func(e events.Event) bool {
					return e.Payload.(events.GateCheckPayload).Kind == events.CheckExecutionPolicy
				}),
				got.indexOf(events.NodeFinished, func(events.Event) bool { return true }),
			}
			if !slices.IsSorted(order) || order[0] < 0 {
				t.Fatalf("event order = %v, want scan, violation, policy check, node_finished", order)
			}
			if len(got.result.Nodes[0].Outputs) != 0 {
				t.Fatal("a blocked node has accepted outputs")
			}
			requireActionableUnobservedCause(t, got.result.Failure)
		})
	}
	t.Run("clean window", func(t *testing.T) {
		got := runWorkspace(t, workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a")), &recordingExecutor{}, &fakeScanner{report: secrets.ScanReport{Examined: 1}}, nil)
		if got.result.State != run.RunSucceeded || len(violationsOf(got.events, "a")) != 0 {
			t.Fatalf("run = %s with %+v, want succeeded and no violation", got.result.State, violationsOf(got.events, "a"))
		}
	})
}

// In audit mode the unread window is recorded and changes nothing: the granted
// node keeps its green secret_scan_unobserved check and gets a recorded
// secrets violation; a write-only Shell node whose paths.write the run detects,
// which before #448 got no event at all, gets a recorded paths_write
// violation. A node whose paths.write is unobserved opens no window and gets
// nothing. Both violations precede node_finished; the run succeeds.
//
// roadmap: F3.9-AC12
func TestAuditRecordsUnobservedScan(t *testing.T) {
	inside, outside := filepath.Join(t.TempDir(), "repo"), filepath.Join(t.TempDir(), "plain")
	nodes := grantedNode("granted") + pathsNode("writer", inside) + pathsNode("outside", outside)
	got := runWorkspace(t, workspaceGraph(t, "{mode: audit}", nodes), &recordingExecutor{}, unreadableWindow(), namedWorkTrees{inside: true})
	if got.result.State != run.RunSucceeded {
		t.Fatalf("run = %s, want succeeded: audit blocks nothing", got.result.State)
	}
	requireUnobservedSecretCheck(t, got.events, "granted")
	for id, permission := range map[string]string{"granted": events.PolicyPermissionSecrets, "writer": events.PolicyPermissionPathsWrite} {
		want := events.PolicyViolationPayload{Permission: permission, Reason: events.PolicyReasonScanUnobserved, Outcome: events.PolicyOutcomeRecorded, Evidence: []string{}}
		if violations := violationsOf(got.events, id); len(violations) != 1 || !equalViolation(violations[0], want) {
			t.Errorf("%s violations = %+v, want %+v", id, violations, want)
		}
		if checks := checksOf(got.events, id, events.CheckExecutionPolicy); len(checks) != 0 {
			t.Errorf("%s: audit recorded an execution_policy check: %+v", id, checks)
		}
		violation := slices.IndexFunc(got.events, func(e events.Event) bool { return e.NodeID == id && e.Type == events.PolicyViolation })
		finished := slices.IndexFunc(got.events, func(e events.Event) bool { return e.NodeID == id && e.Type == events.NodeFinished })
		if violation < 0 || violation > finished {
			t.Errorf("%s: violation at %d, node_finished at %d, want the violation first", id, violation, finished)
		}
	}
	if violations := violationsOf(got.events, "outside"); len(violations) != 0 {
		t.Fatalf("a node without a window recorded %+v", violations)
	}
}

// requireActionableUnobservedCause asserts that the failure names the block
// and what would make the window observable, as a preflight refusal names what
// would make a permission enforceable (requirement 10).
func requireActionableUnobservedCause(t *testing.T, failure *run.Failure) {
	t.Helper()
	if failure == nil || failure.Err == nil {
		t.Fatal("a blocked node has no failure cause")
	}
	for _, want := range []string{"execution policy blocked", "scan_unobserved", "root of a Git work tree", "isolation: worktree", "audit mode"} {
		if !strings.Contains(failure.Err.Error(), want) {
			t.Errorf("failure %q does not name %q", failure.Err, want)
		}
	}
}

func equalViolation(got, want events.PolicyViolationPayload) bool {
	return got.Permission == want.Permission && got.Reason == want.Reason && got.Outcome == want.Outcome &&
		slices.Equal(got.Evidence, want.Evidence) && got.Omitted == want.Omitted
}

// Requirement 18: the gap is recorded without a value even when the scanner's
// error text spells it, in both modes; why the window stayed unread is only the
// closed reference reason on the secret check.
//
// roadmap: F3.9-AC12
func TestUnobservedScanEvidenceHoldsNoSecretValue(t *testing.T) {
	for _, mode := range []string{"{mode: audit}", "{mode: enforce, defaults: {network: on}}"} {
		scanner := &fakeScanner{scanErr: fmt.Errorf("cannot read %s: %w", deliveredCanary, secrets.ErrUnobservable)}
		got := runWorkspace(t, workspaceGraph(t, mode, grantedNode("a")), &recordingExecutor{}, scanner, nil)
		if violations := violationsOf(got.events, "a"); len(violations) != 1 || violations[0].Reason != events.PolicyReasonScanUnobserved {
			t.Fatalf("%s violations = %+v, want one scan_unobserved", mode, violations)
		}
		got.requireNoSecretForms(t, deliveredCanary)
	}
}

// A graph with neither a policy nor secrets opens no window, so an unreadable
// scanner changes nothing: no scanner call and no policy or check event.
//
// roadmap: F3.9-AC12
func TestUnobservedScanLeavesGraphWithoutPolicyOrSecretsUntouched(t *testing.T) {
	def := secretGraph(map[string]graph.NodeDefinition{"a": shellNode(nil)})
	def.Secrets = nil
	scanner := unreadableWindow()
	got := runScanned(t, def, &recordingExecutor{}, scanner)
	if begins, scans := scanner.counts(); begins != 0 || scans != 0 {
		t.Fatalf("begins/scans = %d/%d, want 0/0", begins, scans)
	}
	for _, e := range got.events {
		if e.Type == events.PolicyViolation || e.Type == events.PolicyEvaluated || e.Type == events.GateCheck {
			t.Fatalf("graph without policy or secrets emitted %s", e.Type)
		}
	}
	if got.result.State != run.RunSucceeded {
		t.Fatalf("run = %s, want succeeded", got.result.State)
	}
}

// Requirement 16 for the unobserved block: it goes through the T6 path. A loop
// whose first attempt its Gate accepts is blocked after that attempt, with
// budget left: no retry, the attempt closes as execution_error, no output is
// accepted, and the sibling without a grant runs once and succeeds.
//
// roadmap: F3.9-AC12
func TestUnobservedBlockedLoopNodeIsNotRetriedAndLeavesSiblings(t *testing.T) {
	def := workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", "  a_sibling:\n    type: shell\n    config: {command: /bin/true}\n")
	def.Nodes["b_loop"] = loopingShellNode(3)
	exec := &recordingExecutor{greenAfter: 1}
	got := runWorkspace(t, def, exec, unreadableWindow(), nil)
	requireBlocked(t, got.result, got.events, "b_loop", events.PolicyPermissionSecrets, events.PolicyReasonScanUnobserved)
	if attempts := nodeEvents(got.events, "b_loop", events.AttemptStarted); len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1: a blocked node is not retried", len(attempts))
	}
	finished := nodeEvents(got.events, "b_loop", events.AttemptFinished)
	if outcome := finished[0].Payload.(events.AttemptFinishedPayload).Outcome; outcome != "execution_error" {
		t.Fatalf("attempt outcome = %s, want execution_error", outcome)
	}
	for _, node := range got.result.Nodes {
		if node.NodeID == "b_loop" && len(node.Outputs) != 0 {
			t.Fatal("a blocked loop node has accepted outputs")
		}
		if node.NodeID == "a_sibling" && node.State != run.NodeSucceeded {
			t.Fatalf("sibling = %s, want succeeded", node.State)
		}
	}
	if calls := exec.callsFor("a_sibling", "shell"); len(calls) != 1 {
		t.Fatalf("sibling ran %d times, want once", len(calls))
	}
}
