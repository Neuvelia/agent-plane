package resume

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func (l *logBuilder) evaluated(node, nodeRun, mode string) *logBuilder {
	return l.add(node, nodeRun, events.PolicyEvaluated, events.PolicyEvaluatedPayload{
		Mode: mode, Applied: mode == events.PolicyModeEnforce, ScopeRootKind: events.PolicyRootWorkspace,
		Permissions: []events.PolicyPermission{}, Secrets: []events.PolicySecret{},
	})
}

func (l *logBuilder) policyCheck(node, nodeRun string, kind events.CheckKind, reason string, paths ...string) *logBuilder {
	evidence := []events.GateEvidence{}
	for _, path := range paths {
		entry := events.GateEvidence{Kind: events.EvidenceKind(kind), Source: events.EvidenceSource(kind), Path: path}
		if kind == events.CheckSecretInWorkspace {
			entry.SecretName = "token"
		}
		evidence = append(evidence, entry)
	}
	if len(paths) == 0 {
		evidence = append(evidence, events.GateEvidence{Kind: events.EvidenceKind(kind), Source: events.EvidenceSource(kind)})
	}
	return l.add(node, nodeRun, events.GateCheck, events.GateCheckPayload{
		Version: 1, CheckID: string(kind), Kind: kind, Verdict: events.CheckRed, Reason: reason,
		Scope: events.CheckScope{CheckedInputs: []string{"secrets"}}, Evidence: evidence,
	})
}

func (l *logBuilder) secretFound(node, nodeRun string, paths ...string) *logBuilder {
	return l.policyCheck(node, nodeRun, events.CheckSecretInWorkspace, "secret_found_in_workspace", paths...)
}

func (l *logBuilder) violation(node, nodeRun, permission, reason, outcome string, evidence ...string) *logBuilder {
	return l.add(node, nodeRun, events.PolicyViolation, events.PolicyViolationPayload{
		Permission: permission, Reason: reason, Outcome: outcome, Evidence: append([]string{}, evidence...),
	})
}

// leakingRun is node a of a run in mode, up to its red secret_in_workspace check.
func leakingRun(mode string) *logBuilder {
	return newLog().start("a", "a1").evaluated("a", "a1", mode).secretFound("a", "a1", "leak.txt")
}

// The outcome of a node that an enforced policy blocked is decided, wherever the
// log ends between the first red result and node_finished.
func TestPlanRefusesToRunABlockedNodeAgain(t *testing.T) {
	secret, blocked := events.PolicyReasonSecretInWorkspace, events.PolicyOutcomeBlocked
	violated := func() *logBuilder {
		return leakingRun(events.PolicyModeEnforce).violation("a", "a1", events.PolicyPermissionSecrets, secret, blocked, "leak.txt")
	}
	leak := []LeftoverPath{{NodeID: "a", Path: "leak.txt"}}
	for name, tc := range map[string]struct {
		log    *logBuilder
		paths  []LeftoverPath
		detail []string
	}{
		"after the red secret check":    {leakingRun(events.PolicyModeEnforce), leak, []string{`node a: secret_in_workspace "leak.txt"`, "Remove the value"}},
		"after the blocked violation":   {violated(), leak, []string{`node a: secret_in_workspace "leak.txt"`}},
		"after the red policy check":    {violated().policyCheck("a", "a1", events.CheckExecutionPolicy, secret, "leak.txt"), leak, []string{`"leak.txt"`}},
		"a policy check without others": {newLog().start("a", "a1").policyCheck("a", "a1", events.CheckExecutionPolicy, secret, "leak.txt"), leak, []string{`"leak.txt"`}},
		"a refused launch": {newLog().start("a", "a1").evaluated("a", "a1", events.PolicyModeEnforce).
			violation("a", "a1", events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused, blocked, "/bin/sh"),
			[]LeftoverPath{}, []string{`node a: launch_refused "/bin/sh"`, "Change the command or the policy"}},
		"an out-of-scope write": {newLog().start("a", "a1").evaluated("a", "a1", events.PolicyModeEnforce).
			violation("a", "a1", events.PolicyPermissionPathsWrite, events.PolicyReasonOutOfScopeWrite, blocked, "stray.txt"),
			[]LeftoverPath{}, []string{`node a: out_of_scope_write "stray.txt"`, "Widen paths.write"}},
		"an unreadable workspace": {newLog().start("a", "a1").evaluated("a", "a1", events.PolicyModeEnforce).
			violation("a", "a1", events.PolicyPermissionSecrets, events.PolicyReasonScanUnobserved, blocked),
			[]LeftoverPath{}, []string{"node a: scan_unobserved", "Git work tree"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, selection := range []Selection{{Retry: []string{"a"}}, {}} {
				refusal := mustRefuse(t, tc.log, goodFacts(), selection, CodePolicyBlocked)
				if !reflect.DeepEqual(refusal.Nodes, []string{"a"}) || !reflect.DeepEqual(refusal.Paths, tc.paths) {
					t.Fatalf("refusal = %+v", refusal)
				}
				for _, part := range append(tc.detail, "start a new run") {
					if !strings.Contains(refusal.Detail, part) {
						t.Errorf("detail %q lacks %q", refusal.Detail, part)
					}
				}
			}
		})
	}
}

func TestPlanRunsANodeAgainThatNoPolicyBlocked(t *testing.T) {
	recorded := leakingRun(events.PolicyModeAudit).
		violation("a", "a1", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace, events.PolicyOutcomeRecorded, "leak.txt")
	for name, l := range map[string]*logBuilder{
		"audit mode only recorded it": recorded,
		"no policy was evaluated":     newLog().start("a", "a1").secretFound("a", "a1", "leak.txt"),
		"enforce mode found nothing":  newLog().start("a", "a1").evaluated("a", "a1", events.PolicyModeEnforce),
	} {
		if plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"a"}}); !reflect.DeepEqual(plan.Retried, []string{"a"}) {
			t.Errorf("%s: plan = %+v", name, plan)
		}
	}
}

func TestPlanNamesEveryBlockedNodeAndOnlyThose(t *testing.T) {
	l := leakingRun(events.PolicyModeEnforce).start("c", "c1").evaluated("c", "c1", events.PolicyModeEnforce).secretFound("c", "c1", "leak.txt", "other.txt")
	l.start("b", "b1")
	refusal := mustRefuse(t, l, goodFacts(), Selection{Retry: []string{"a", "b", "c"}}, CodePolicyBlocked)
	if !reflect.DeepEqual(refusal.Nodes, []string{"a", "c"}) || len(refusal.Paths) != 3 || strings.Count(refusal.Detail, "Remove the value") != 1 {
		t.Fatalf("refusal = %+v", refusal)
	}
}

func TestPlanStillFinishesARunWithABlockedNode(t *testing.T) {
	for name, l := range map[string]*logBuilder{
		"after a failed node": leakingRun(events.PolicyModeEnforce).start("c", "c1").fail("c", "c1"),
		"after a run cancel":  leakingRun(events.PolicyModeEnforce).cancelRun(events.ReasonUserCancel),
	} {
		if plan := mustBuild(t, l, goodFacts(), Selection{}); !plan.Finish.Ends() || len(plan.Retried) != 0 {
			t.Errorf("%s: plan = %+v", name, plan)
		}
	}
}

// runtime.Resume runs what Check accepts, so a plan that was not made by Build
// cannot run a blocked node again either.
func TestCheckRefusesAPlanThatRunsABlockedNodeAgain(t *testing.T) {
	plan := mustBuild(t, leakingRun(events.PolicyModeAudit), goodFacts(), Selection{Retry: []string{"a"}})
	_, err := Check(leakingRun(events.PolicyModeEnforce).events, chainGraph(), plan, nil)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodePolicyBlocked {
		t.Fatalf("Check = %v", err)
	}
}
