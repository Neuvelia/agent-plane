package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/agent"
	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/domain/secrets"
	"agentplane/internal/gitstate"
	"agentplane/internal/runtime"
)

// An Agent's paths.write (F3.9a T7), with real Git worktrees and a fake
// adapter.

// writeOnly declares paths.write on a node.
func writeOnly(d *graph.Definition, id string, patterns ...any) {
	n := d.Nodes[id]
	n.Config["policy"] = map[string]any{"paths": map[string]any{"write": append([]any{}, patterns...)}}
	d.Nodes[id] = n
}

func containedOptions(w runtime.WorkspaceManager, mode graph.PolicyMode) runtime.Options {
	options := gitOptions(w, "")
	options.Policy = runtime.PolicyOptions{
		Mode: mode, Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, Paths: absoluteRoots{},
		Mechanisms: permissions.Mechanisms{AgentWorktreeIntegrationChecks: true},
		WorkTrees:  everyWorkTree{},
	}
	return options
}

type everyWorkTree struct{}

func (everyWorkTree) WorkTreeRoot(context.Context, string) bool { return true }

func runContained(t *testing.T, d *graph.Definition, e runtime.Executor, options runtime.Options) run.Result {
	t.Helper()
	result, err := runtime.Run(context.Background(), d, nil, e, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// oneWriter is an isolated Agent "a" allowed to write below src/ and docs.txt,
// with attempts left, whose edit is edit.
func oneWriter(t *testing.T, src string, edit func(t *testing.T, dir string)) (*graph.Definition, *loopAdapter) {
	t.Helper()
	d := unitGraph(src, []string{"a"}, "a")
	d.Nodes["a"].Loop.MaxAttempts = 3
	writeOnly(d, "a", "src/**", "docs.txt")
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		edit(t, in.Workspace)
		return true
	})
	return d, a
}

// writtenRepo is isoRepo with src/in.txt and an ignore rule for *.log.
func writtenRepo(t *testing.T) string {
	t.Helper()
	src := isoRepo(t)
	isoMkdir(t, src, "src")
	isoWrite(t, src, "src/in.txt", "in\n")
	isoWrite(t, src, ".gitignore", "*.log\n")
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-q", "-m", "src")
	return src
}

func isoMkdir(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
		t.Errorf("creating %s: %v", name, err)
	}
}

func isoRemove(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		t.Errorf("removing %s: %v", name, err)
	}
}

func isoRename(t *testing.T, dir, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
		t.Errorf("renaming %s: %v", from, err)
	}
}

// requireContainedBlock checks that node id ended policy_blocked for the
// sorted paths, and that nothing of it was integrated.
func requireContainedBlock(t *testing.T, result run.Result, id string, paths ...string) {
	t.Helper()
	node, ok := nodeOf(result, id)
	if !ok || node.State != run.NodeFailed || node.Failure == nil || node.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("node %s = %+v failure %+v, want policy_blocked", id, node, node.Failure)
	}
	violations := violationsOf(result.Events, id)
	if len(violations) != 1 {
		t.Fatalf("violations = %+v, want one", violations)
	}
	v := violations[0]
	if v.Permission != events.PolicyPermissionPathsWrite || v.Reason != events.PolicyReasonOutOfScopeWrite || v.Outcome != events.PolicyOutcomeBlocked || !slices.Equal(v.Evidence, paths) {
		t.Fatalf("violation = %+v, want blocked out_of_scope_write %q", v, paths)
	}
	checks := checksOf(result.Events, id, events.CheckExecutionPolicy)
	if len(checks) != 1 || checks[0].Verdict != events.CheckRed {
		t.Fatalf("policy checks = %+v, want one red", checks)
	}
	if len(nodeEvents(result.Events, id, events.WorkspaceIntegrated)) != 0 {
		t.Fatal("a blocked unit was integrated")
	}
	if len(node.Outputs) != 0 || node.AcceptedAttemptID != "" {
		t.Fatalf("a blocked node shows accepted outputs: %+v", node)
	}
}

func nodeOf(result run.Result, id string) (run.NodeResult, bool) {
	for _, node := range result.Nodes {
		if node.NodeID == id {
			return node, true
		}
	}
	return run.NodeResult{}, false
}

// Criterion 10: without a worktree nothing can refuse the change, so the run is
// refused before it starts.
//
// roadmap: F3.9-AC1
func TestEnforceAgentPathsWriteRequiresIsolation(t *testing.T) {
	d := unitGraph(isoRepo(t), []string{"a"})
	writeOnly(d, "a", "src/**")
	a := newLoopAdapter()
	var live []events.Event
	options := containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce)
	sink := make(chan events.Event, 64)
	options.LiveEvents = sink
	_, err := runtime.Run(context.Background(), d, nil, compose(a), options)
	close(sink)
	for e := range sink {
		live = append(live, e)
	}
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("err = %v, want a preflight error", err)
	}
	diagnostic := preflight.Diagnostics.Diagnostics[0]
	if diagnostic.Code != permissions.CodeUnenforceable || !strings.Contains(diagnostic.Suggestion, "isolation: worktree") {
		t.Fatalf("diagnostic = %+v", diagnostic)
	}
	if len(a.calls) != 0 || len(live) != 0 {
		t.Fatalf("%d calls and %d events, want none", len(a.calls), len(live))
	}
}

// Criterion 11 (requirements 15 and 16): the change stays in the worktree. The
// node is blocked at once with attempts left, its Gate never runs, and the
// sibling integrated before it keeps its result.
//
// roadmap: F3.9-AC1, F3.9-AC5
func TestIsolatedAgentOutOfScopeWriteIsNotIntegrated(t *testing.T) {
	src := writtenRepo(t)
	before := sourceFingerprint(t, src)
	d := unitGraph(src, []string{"a", "z"}, "a", "z")
	d.Nodes["z"].Loop.MaxAttempts = 3
	writeOnly(d, "z", "src/**")
	a, count := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if in.Task == "a" {
			isoWrite(t, in.Workspace, "a.txt", "A\n")
			return true
		}
		isoWrite(t, in.Workspace, "src/in.txt", "changed\n")
		isoWrite(t, in.Workspace, "stray.txt", "stray\n")
		isoWrite(t, in.Workspace, "b.txt", "B\n")
		return true
	})
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "z", "b.txt", "stray.txt")
	if count("z") != 1 || len(nodeEvents(result.Events, "z", events.AttemptStarted)) != 1 {
		t.Fatalf("the blocked node was retried: %d calls", count("z"))
	}
	if checks := nodeEvents(result.Events, "z", events.GateCheck); len(checks) != 1 {
		t.Fatalf("%d checks, want only the policy check: the Gate must not run", len(checks))
	}
	if len(nodeEvents(result.Events, "z", events.ReturnEnvelope)) != 0 {
		t.Fatal("a blocked attempt published an envelope")
	}
	var order []events.Type
	for _, e := range result.Events {
		switch {
		case e.NodeID != "z":
		case e.Type == events.PolicyEvaluated, e.Type == events.AttemptStarted, e.Type == events.PolicyViolation,
			e.Type == events.GateCheck, e.Type == events.AttemptFinished, e.Type == events.NodeFinished:
			order = append(order, e.Type)
		}
	}
	want := []events.Type{events.PolicyEvaluated, events.AttemptStarted, events.PolicyViolation, events.GateCheck, events.AttemptFinished, events.NodeFinished}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	violation := nodeEvents(result.Events, "z", events.PolicyViolation)[0]
	if violation.AttemptID == "" || violation.AttemptID != nodeEvents(result.Events, "z", events.AttemptStarted)[0].AttemptID {
		t.Fatalf("violation attempt = %q", violation.AttemptID)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
	iso := result.Isolation
	if got := isoGit(t, src, "diff", "--name-only", iso.BaseSHA, iso.IntegratedRef); got != "a.txt" {
		t.Fatalf("integrated changes = %q, want only the sibling's", got)
	}
	if len(iso.Units) != 1 || iso.Units[0].NodeID != "a" {
		t.Fatalf("units = %+v, want only the sibling's ref", iso.Units)
	}
	if refs := isoGit(t, src, "for-each-ref", "--format=%(refname)", "refs/agentplane"); strings.Count(refs, "/units/") != 1 {
		t.Fatalf("refs = %q, want one unit ref", refs)
	}
	sibling, _ := nodeOf(result, "a")
	if sibling.State != run.NodeSucceeded {
		t.Fatalf("sibling = %+v", sibling)
	}
}

// Every way a change reaches integration is held to the patterns, and only
// that: ignored files and rewrites of the same content are not delivered.
func TestEnforceAgentWritesAreComparedWithTheBaseCommit(t *testing.T) {
	cases := map[string]struct {
		edit    func(t *testing.T, dir string)
		blocked []string
	}{
		"inside": {edit: func(t *testing.T, dir string) {
			isoWrite(t, dir, "src/in.txt", "changed\n")
			isoWrite(t, dir, "src/new.txt", "new\n")
			isoWrite(t, dir, "docs.txt", "docs\n")
		}},
		"ignored file": {edit: func(t *testing.T, dir string) { isoWrite(t, dir, "debug.log", "ignored\n") }},
		"same content": {edit: func(t *testing.T, dir string) { isoWrite(t, dir, "a.txt", "a\n") }},
		"untracked":    {edit: func(t *testing.T, dir string) { isoWrite(t, dir, "new.txt", "x\n") }, blocked: []string{"new.txt"}},
		"deletion":     {edit: func(t *testing.T, dir string) { isoRemove(t, dir, "a.txt") }, blocked: []string{"a.txt"}},
		"rename out of scope": {
			edit:    func(t *testing.T, dir string) { isoRename(t, dir, "src/in.txt", "out.txt") },
			blocked: []string{"out.txt"},
		},
		"rename into scope": {
			edit:    func(t *testing.T, dir string) { isoRename(t, dir, "a.txt", "src/a.txt") },
			blocked: []string{"a.txt"},
		},
		"committed by the agent": {
			edit: func(t *testing.T, dir string) {
				isoWrite(t, dir, "a.txt", "committed\n")
				isoGit(t, dir, "commit", "-qam", "agent")
			},
			blocked: []string{"a.txt"},
		},
		"staged and then restored on disk": {
			edit: func(t *testing.T, dir string) {
				isoWrite(t, dir, "a.txt", "staged\n")
				isoGit(t, dir, "add", "a.txt")
				isoGit(t, dir, "update-index", "--assume-unchanged", "a.txt")
				isoWrite(t, dir, "a.txt", "a\n")
			},
			blocked: []string{"a.txt"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d, a := oneWriter(t, writtenRepo(t), tc.edit)
			result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
			if tc.blocked != nil {
				requireContainedBlock(t, result, "a", tc.blocked...)
				if checks := eventsOf(result, events.GateCheck); len(checks) != 1 {
					t.Fatalf("%d checks, want only the policy check: the attempt's check must precede the Gate", len(checks))
				}
				return
			}
			if result.State != run.RunSucceeded || len(eventsOf(result, events.WorkspaceIntegrated)) != 1 || len(eventsOf(result, events.PolicyViolation)) != 0 {
				t.Fatalf("state %s failure %+v", result.State, result.Failure)
			}
		})
	}
}

// A test_command Gate runs a graph command in the worktree, and what it writes
// is integrated like the Agent's own files.
func TestFileWrittenByAGreenGateBlocksTheNode(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
	d.Nodes["a"] = withTestCommand(d.Nodes["a"], d.Nodes["a"].Config["workspace"].(string), `echo x >gate.txt`)
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || node.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("failure = %+v", node.Failure)
	}
	if v := violationsOf(result.Events, "a"); len(v) != 1 || !slices.Equal(v[0].Evidence, []string{"gate.txt"}) {
		t.Fatalf("violations = %+v", v)
	}
	if len(eventsOf(result, events.ReturnEnvelope)) != 0 || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 || len(a.calls) != 1 {
		t.Fatalf("the blocked attempt was accepted or retried: %d calls", len(a.calls))
	}
	finished := eventsOf(result, events.AttemptFinished)
	if len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "execution_error" {
		t.Fatalf("attempts = %+v", finished)
	}
}

// deliveredSeam replaces what the per-attempt check sees.
type deliveredSeam struct {
	*gitWorkspaces
	delivered func(context.Context, runtime.Workspace) ([]string, error)
}

func (s deliveredSeam) Delivered(ctx context.Context, w runtime.Workspace) ([]string, error) {
	return s.delivered(ctx, w)
}

// A write that lands after the last check and before the snapshot is refused by
// Integrate. The values the node had already accepted are withdrawn: not in the
// result, not kept and not seen downstream.
func TestIntegrateRefusalWithdrawsAcceptedOutputs(t *testing.T) {
	src := writtenRepo(t)
	d := isolatedLoop(src)
	writeOnly(d, "work", "src/**")
	a, _ := editAdapter(t, func(*testing.T, agent.AgentExecutionInput, int) bool { return true })
	workspaces := newGitWorkspaces(t)
	checks := 0
	late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		seen, err := workspaces.Delivered(ctx, w)
		if checks++; checks == 2 { // the check that follows the green Gate
			isoWrite(t, w.Path(), "late.txt", "late\n")
		}
		return seen, err
	}}
	executor := compose(a)
	downstream := 0
	executor.downstream = func(map[string]graph.Value) { downstream++ }
	log := &failingLog{}
	kept := &keptValues{log: log}
	options := containedOptions(late, graph.PolicyModeEnforce)
	options.AcceptedValues, options.Persist = kept, log.persist
	options.RecordValues = true
	result := runContained(t, d, executor, options)
	requireContainedBlock(t, result, "work", "late.txt")
	if len(eventsOf(result, events.ReturnEnvelope)) != 1 || violationAttempt(result, "work") == "" {
		t.Fatal("the node must have been accepted before Integrate refused it")
	}
	if len(result.Isolation.Units) != 1 || result.Isolation.Units[0].Integrated {
		t.Fatalf("units = %+v, want one that was not integrated", result.Isolation.Units)
	}
	if downstream != 0 || len(kept.texts) != 0 {
		t.Fatalf("downstream ran %d times and %d values were kept, want neither", downstream, len(kept.texts))
	}
	for _, e := range eventsOf(result, events.ValueRecorded) {
		if e.NodeID == "work" {
			t.Fatalf("a withdrawn value was recorded: %+v", e)
		}
	}
	if refs := isoGit(t, src, "for-each-ref", "--format=%(refname)", "refs/agentplane"); strings.Contains(refs, "integrated") {
		t.Fatalf("the integration ref moved: %q", refs)
	}
}

func violationAttempt(result run.Result, id string) events.AttemptID {
	for _, e := range nodeEvents(result.Events, id, events.PolicyViolation) {
		return e.AttemptID
	}
	return ""
}

// A check that cannot read the worktree accepts nothing.
func TestUnreadableChangesFailTheNode(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
	workspaces := newGitWorkspaces(t)
	unreadable := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
		return nil, errors.New("git could not inspect the worktree contents")
	}}
	result := runContained(t, d, compose(a), containedOptions(unreadable, graph.PolicyModeEnforce))
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || node.Failure.Kind != run.FailureExecutor {
		t.Fatalf("failure = %+v", node.Failure)
	}
	finished := eventsOf(result, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload)
	if !slices.Contains(finished.DiagnosticCodes, "E_WORKSPACE_CHECK") {
		t.Fatalf("codes = %v", finished.DiagnosticCodes)
	}
	if len(eventsOf(result, events.WorkspaceIntegrated)) != 0 || len(eventsOf(result, events.ReturnEnvelope)) != 0 || len(a.calls) != 1 {
		t.Fatal("an unchecked attempt was accepted or retried")
	}
}

func TestCancellationDuringTheChangeCheckStaysCancellation(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	ctx, cancel := context.WithCancel(context.Background())
	workspaces := newGitWorkspaces(t)
	cancelled := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, _ runtime.Workspace) ([]string, error) {
		cancel()
		return nil, errors.New("git was stopped")
	}}
	result, err := runtime.Run(ctx, d, nil, compose(a), containedOptions(cancelled, graph.PolicyModeEnforce))
	if err != nil {
		t.Fatal(err)
	}
	node, _ := nodeOf(result, "a")
	if node.State != run.NodeCancelled || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatalf("node = %+v", node)
	}
}

// gitScanner observes a directory with gitstate, as the CLI's scanner does.
type gitScanner struct{}

func (gitScanner) Begin(ctx context.Context, root string) (runtime.ScanWindow, error) {
	baseline, err := gitstate.Capture(ctx, root)
	if err != nil {
		return nil, err
	}
	return gitWindow{baseline}, nil
}

type gitWindow struct{ baseline gitstate.Baseline }

func (w gitWindow) Scan(ctx context.Context, _ []secrets.ScanTarget) (secrets.ScanReport, error) {
	changed, err := gitstate.Changed(ctx, w.baseline)
	return secrets.ScanReport{Changed: changed}, err
}

// Criterion A19 (requirement 11): audit mode records an out-of-scope write and
// changes nothing, in a shared workspace and in a worktree.
//
// roadmap: F3.9-AC14, F3.9-AC6
func TestAuditAgentOutOfScopeWriteIsRecorded(t *testing.T) {
	for name, isolated := range map[string]bool{"shared": false, "isolated": true} {
		for _, readable := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "", false: " unreadable"}[readable], func(t *testing.T) {
				src := writtenRepo(t)
				d, a := oneWriter(t, src, func(t *testing.T, dir string) {
					isoWrite(t, dir, "src/in.txt", "changed\n")
					isoWrite(t, dir, "stray.txt", "stray\n")
				})
				if !isolated {
					delete(d.Nodes["a"].Config, "isolation")
				}
				options := containedOptions(newGitWorkspaces(t), graph.PolicyModeAudit)
				options.WorkspaceScanner = gitScanner{}
				want := events.PolicyViolationPayload{Permission: events.PolicyPermissionPathsWrite, Reason: events.PolicyReasonOutOfScopeWrite, Outcome: events.PolicyOutcomeRecorded, Evidence: []string{"stray.txt"}}
				if !readable {
					options.WorkspaceScanner = &fakeScanner{beginErr: secrets.ErrUnobservable}
					want.Reason, want.Evidence = events.PolicyReasonScanUnobserved, []string{}
				}
				result := runContained(t, d, compose(a), options)
				if result.State != run.RunSucceeded {
					t.Fatalf("state %s failure %+v", result.State, result.Failure)
				}
				v := violationsOf(result.Events, "a")
				if len(v) != 1 || v[0].Reason != want.Reason || v[0].Outcome != want.Outcome || v[0].Permission != want.Permission || !slices.Equal(v[0].Evidence, want.Evidence) {
					t.Fatalf("violations = %+v, want %+v", v, want)
				}
				if len(checksOf(result.Events, "a", events.CheckExecutionPolicy)) != 0 {
					t.Fatal("audit mode produced a policy check")
				}
				if isolated && isoGit(t, src, "show", result.Isolation.IntegratedRef+":stray.txt") != "stray" {
					t.Fatal("audit mode kept the file back from integration")
				}
			})
		}
	}
}

// An Agent without paths.write gets no new Git call and no new event.
func TestAgentWithoutPathsWriteIsNotChecked(t *testing.T) {
	for name, policy := range map[string]graph.PolicyConfig{"no policy": nil, "policy without paths": {"mode": "enforce"}} {
		t.Run(name, func(t *testing.T) {
			d := unitGraph(writtenRepo(t), []string{"a"}, "a")
			d.Policy = policy
			a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
				isoWrite(t, in.Workspace, "stray.txt", "x\n")
				return true
			})
			workspaces := newGitWorkspaces(t)
			unused := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
				t.Error("the change check ran")
				return nil, nil
			}}
			options := containedOptions(unused, "")
			options.WorkspaceScanner = &fakeScanner{beginErr: secrets.ErrUnobservable}
			result := runContained(t, d, compose(a), options)
			if result.State != run.RunSucceeded || len(eventsOf(result, events.PolicyViolation)) != 0 || len(eventsOf(result, events.WorkspaceIntegrated)) != 1 {
				t.Fatalf("state %s failure %+v", result.State, result.Failure)
			}
		})
	}
}

// An attempt that failed can have written out of scope too: the node ends
// policy_blocked, not as an ordinary failure.
func TestFailedAttemptIsStillHeldToPathsWrite(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "stray.txt", "x\n")
		return agent.AgentExecutionOutput{}, errors.New("the adapter failed")
	}
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "a", "stray.txt")
}

// A check that fails after a green Gate accepts nothing either.
func TestUnreadableChangesAfterAGreenGatePublishNothing(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
	workspaces := newGitWorkspaces(t)
	calls := 0
	second := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		if calls++; calls == 2 {
			return nil, errors.New("git could not inspect the worktree contents")
		}
		return workspaces.Delivered(ctx, w)
	}}
	result := runContained(t, d, compose(a), containedOptions(second, graph.PolicyModeEnforce))
	finished := eventsOf(result, events.AttemptFinished)
	if result.State != run.RunFailed || len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "execution_error" {
		t.Fatalf("state %s attempts %+v", result.State, finished)
	}
	if len(eventsOf(result, events.ReturnEnvelope)) != 0 || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatal("an unchecked attempt was accepted")
	}
}

// Requirement 18: a path that spells a redacted value is redacted in the
// evidence of the attempt's check and of the refused integration.
//
// roadmap: F3.9-AC11
func TestContainedViolationEvidenceHoldsNoRedactedValue(t *testing.T) {
	const value = "s3cretvalue"
	for name, lateAt := range map[string]int{"attempt": 1, "integration": 2} {
		t.Run(name, func(t *testing.T) {
			d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
			workspaces := newGitWorkspaces(t)
			calls := 0
			late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
				calls++
				if calls == lateAt && lateAt == 1 {
					isoWrite(t, w.Path(), value+".txt", "x\n")
				}
				seen, err := workspaces.Delivered(ctx, w)
				if calls == lateAt && lateAt == 2 {
					isoWrite(t, w.Path(), value+".txt", "x\n")
				}
				return seen, err
			}}
			options := containedOptions(late, graph.PolicyModeEnforce)
			options.LogRedactions = []string{value}
			result := runContained(t, d, compose(a), options)
			violations := violationsOf(result.Events, "a")
			if len(violations) != 1 || len(violations[0].Evidence) != 1 || strings.Contains(violations[0].Evidence[0], value) {
				t.Fatalf("violations = %+v", violations)
			}
		})
	}
}
