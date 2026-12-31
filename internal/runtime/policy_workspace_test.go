package runtime_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Workspace checks of the execution policy (F3.9a T6b): the secret scan and
// the paths.write detection over the F3.8 scan window, with fake ports.

// absoluteRoots resolves scope roots lexically; the tests use directories
// that need no symbolic-link resolution.
type absoluteRoots struct{}

func (absoluteRoots) Resolve(path string) (string, error) { return filepath.Abs(path) }

// namedWorkTrees is a WorkTreeProber that finds a Git work tree only in the
// named directories.
type namedWorkTrees map[string]bool

func (n namedWorkTrees) WorkTreeRoot(_ context.Context, dir string) bool { return n[dir] }

// workspaceGraph parses a graph with one granted secret, gh_token.
func workspaceGraph(t *testing.T, policy, nodes string) *graph.Definition {
	t.Helper()
	document := "schema_version: 0\nid: workspace\ninputs: {}\nsecrets:\n  gh_token: {secret_ref: env/GITHUB_TOKEN}\npolicy: " + policy + "\nnodes:\n" + nodes + "edges: []\noutputs: {}\n"
	definition, err := yamlgraph.Parse([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func grantedNode(id string) string {
	return "  " + id + ":\n    type: shell\n    config: {command: /bin/true, secret_env: {GH_TOKEN: gh_token}}\n"
}

// runWorkspace runs def over fake ports. With nil trees the runner's own
// directory, where grantedNode works, is a Git work tree.
func runWorkspace(t *testing.T, def *graph.Definition, exec runtime.Executor, scanner runtime.WorkspaceScanner, trees namedWorkTrees) scanRun {
	t.Helper()
	if trees == nil {
		trees = namedWorkTrees{"": true}
	}
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	options.WorkspaceScanner = scanner
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: trees, Paths: absoluteRoots{}}
	result, err := runtime.Run(context.Background(), def, nil, exec, options)
	if err != nil {
		t.Fatal(err)
	}
	return scanRun{result: result, events: sink}
}

type fakeFacts struct{ facts permissions.Facts }

func (f fakeFacts) Probe(context.Context) (permissions.Facts, error) { return f.facts, nil }

func violationsOf(all []events.Event, id string) []events.PolicyViolationPayload {
	var out []events.PolicyViolationPayload
	for _, e := range nodeEvents(all, id, events.PolicyViolation) {
		out = append(out, e.Payload.(events.PolicyViolationPayload))
	}
	return out
}

func checksOf(all []events.Event, id string, kind events.CheckKind) []events.GateCheckPayload {
	var out []events.GateCheckPayload
	for _, e := range nodeEvents(all, id, events.GateCheck) {
		if check := e.Payload.(events.GateCheckPayload); check.Kind == kind {
			out = append(out, check)
		}
	}
	return out
}

// Criterion A4 (requirement 16): in enforce mode a red secret_in_workspace
// check blocks the node with a blocked policy_violation of permission secrets
// and a red execution_policy Check Result; the trace reads the scan result,
// then the violation, then the policy check, then the failure. The Check
// Result keeps its reason secret_found_in_workspace (decision 4 = A on #414).
// In audit mode the violation is only recorded and the node succeeds.
//
// roadmap: F3.9-AC9
func TestEnforceSecretInWorkspaceBlocksNode(t *testing.T) {
	t.Run("enforce", func(t *testing.T) {
		got := runWorkspace(t, workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a")), &recordingExecutor{}, &fakeScanner{report: leakReport("leak.txt")}, nil)
		requireBlocked(t, got.result, got.events, "a", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
		if violation := violationsOf(got.events, "a")[0]; !slices.Equal(violation.Evidence, []string{"leak.txt"}) {
			t.Fatalf("evidence = %q, want the leaking path", violation.Evidence)
		}
		if checks := got.secretChecks(); len(checks) != 1 || checks[0].Reason != "secret_found_in_workspace" {
			t.Fatalf("secret checks = %+v, want one red secret_found_in_workspace", checks)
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
	})
	t.Run("audit", func(t *testing.T) {
		got := runWorkspace(t, workspaceGraph(t, "{mode: audit}", grantedNode("a")), &recordingExecutor{}, &fakeScanner{report: leakReport("leak.txt")}, nil)
		if got.result.State != run.RunSucceeded {
			t.Fatalf("run = %s, want succeeded: audit blocks nothing", got.result.State)
		}
		violations := violationsOf(got.events, "a")
		if len(violations) != 1 || violations[0].Permission != events.PolicyPermissionSecrets || violations[0].Outcome != events.PolicyOutcomeRecorded {
			t.Fatalf("violations = %+v, want one recorded secrets violation", violations)
		}
		if checks := checksOf(got.events, "a", events.CheckExecutionPolicy); len(checks) != 0 {
			t.Fatalf("audit recorded an execution_policy check: %+v", checks)
		}
	})
}

// sharedWorkspace models one Git work tree that several nodes write in: a
// window sees every file changed after its Begin, whoever changed it.
type sharedWorkspace struct {
	mu      sync.Mutex
	changed []string
}

func (w *sharedWorkspace) write(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changed = append(w.changed, path)
}

func (w *sharedWorkspace) Begin(context.Context, string) (runtime.ScanWindow, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return sharedWindow{workspace: w, from: len(w.changed)}, nil
}

// SearchWorkTree is for a resume, which these runs are not.
func (*sharedWorkspace) SearchWorkTree(context.Context, string, secrets.RunStart, []secrets.ScanTarget) (secrets.ScanReport, error) {
	return secrets.ScanReport{}, secrets.ErrUnobservable
}

type sharedWindow struct {
	workspace *sharedWorkspace
	from      int
}

// Scan reports every file changed since Begin as holding the granted value.
func (s sharedWindow) Scan(context.Context, []secrets.ScanTarget) (secrets.ScanReport, error) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	report := secrets.ScanReport{Changed: append([]string{}, s.workspace.changed[s.from:]...)}
	for _, path := range report.Changed {
		report.Findings = append(report.Findings, secrets.ScanFinding{Path: path, Secret: "gh_token"})
	}
	return report, nil
}

// leakingPair runs two granted nodes at once: both start (so both windows are
// open), then "leaker" writes the value and "bystander" returns only after
// that write, so its window ends after it.
type leakingPair struct {
	recordingExecutor
	workspace *sharedWorkspace
	started   sync.WaitGroup
	written   chan struct{}
}

func (p *leakingPair) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	p.started.Done()
	p.started.Wait()
	if id == "leaker" {
		p.workspace.write("leak.txt")
		close(p.written)
	} else {
		<-p.written
	}
	return p.recordingExecutor.ExecuteNodeObserved(ctx, id, n, in, o)
}

func (p *leakingPair) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	out, _, err := p.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return out, err
}

// Owner decision 3 = A on #414: F3.8 attribution is kept. In a shared
// workspace a window cannot tell who wrote a file, so every grant holder whose
// window saw the leak is blocked, including the bystander that wrote nothing
// (fail closed, documented over-blocking).
//
// roadmap: F3.9-AC9
func TestSecretInSharedWorkspaceBlocksEveryGrantHolderInTheWindow(t *testing.T) {
	workspace := &sharedWorkspace{}
	pair := &leakingPair{workspace: workspace, written: make(chan struct{})}
	pair.started.Add(2)
	def := workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("bystander")+grantedNode("leaker"))
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	options.WorkspaceScanner, options.MaxConcurrency = workspace, 2
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
	result, err := runtime.Run(context.Background(), def, nil, pair, options)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bystander", "leaker"} {
		violations := violationsOf(sink, id)
		if len(violations) != 1 || violations[0].Outcome != events.PolicyOutcomeBlocked || !slices.Equal(violations[0].Evidence, []string{"leak.txt"}) {
			t.Errorf("%s violations = %+v, want one blocked naming leak.txt", id, violations)
		}
	}
	for _, node := range result.Nodes {
		if node.State != run.NodeFailed || node.Failure == nil || node.Failure.Kind != run.FailurePolicyBlocked {
			t.Errorf("%s = %s / %+v, want policy_blocked", node.NodeID, node.State, node.Failure)
		}
	}
}

// Criterion 12 for the secret block: the scan runs after the loop's last
// attempt, here the first, accepted by its Gate. The block ends the loop with
// budget left (the attempt closes as execution_error, its green Gate check
// stays recorded, no output is accepted) and the sibling runs exactly once and
// succeeds.
//
// roadmap: F3.9-AC5
func TestSecretBlockedLoopNodeIsNotRetriedAndLeavesSiblings(t *testing.T) {
	def := workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", "  a_sibling:\n    type: shell\n    config: {command: /bin/true}\n")
	def.Nodes["b_loop"] = loopingShellNode(3)
	exec := &recordingExecutor{greenAfter: 1}
	got := runWorkspace(t, def, exec, &fakeScanner{report: leakReport("leak.txt")}, nil)
	requireBlocked(t, got.result, got.events, "b_loop", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
	if attempts := nodeEvents(got.events, "b_loop", events.AttemptStarted); len(attempts) != 1 {
		t.Fatalf("attempts = %d, want 1: a blocked node is not retried", len(attempts))
	}
	finished := nodeEvents(got.events, "b_loop", events.AttemptFinished)
	if outcome := finished[0].Payload.(events.AttemptFinishedPayload).Outcome; outcome != "execution_error" {
		t.Fatalf("attempt outcome = %s, want execution_error", outcome)
	}
	if gates := checksOf(got.events, "b_loop", events.CheckJSONPredicate); len(gates) != 1 || gates[0].Verdict != events.CheckGreen {
		t.Fatalf("attempt Gate checks = %+v, want the one green check kept in the trace", gates)
	}
	if calls := exec.callsFor("a_sibling", "shell"); len(calls) != 1 {
		t.Fatalf("sibling ran %d times, want once", len(calls))
	}
	for _, node := range got.result.Nodes {
		if node.NodeID == "a_sibling" && node.State != run.NodeSucceeded {
			t.Fatalf("sibling = %s, want succeeded", node.State)
		}
	}
}

// writeScanner reports the given changed files and no finding.
func writeScanner(changed ...string) *fakeScanner {
	return &fakeScanner{report: secrets.ScanReport{Changed: changed}}
}

func pathsNode(id, cwd string) string {
	return "  " + id + ":\n    type: shell\n    config: {command: /bin/true, cwd: " + cwd + ", policy: {paths: {write: [\"out/**\", \"notes.txt\"]}, network: off}}\n"
}

func evaluatedOf(t *testing.T, all []events.Event, id string) map[string]events.PolicyPermission {
	t.Helper()
	evaluated := nodeEvents(all, id, events.PolicyEvaluated)
	if len(evaluated) != 1 {
		t.Fatalf("%s policy_evaluated = %d, want 1", id, len(evaluated))
	}
	out := map[string]events.PolicyPermission{}
	for _, p := range evaluated[0].Payload.(events.PolicyEvaluatedPayload).Permissions {
		out[p.Name] = p
	}
	return out
}

// Criterion 14 (F3.9-AC6): in audit mode what this machine cannot observe is
// marked unobserved, never claimed: Shell network (no mechanism sees a
// connection) and paths.write of a node whose cwd is not a Git work tree. The
// node in a work tree is detected, its out-of-scope writes are recorded, and
// the run succeeds. In enforce mode both requests are unenforceable instead
// and the run fails preflight.
//
// roadmap: F3.9-AC6
func TestAuditMarksUnobservablePermissions(t *testing.T) {
	inside, outside := filepath.Join(t.TempDir(), "repo"), filepath.Join(t.TempDir(), "plain")
	nodes := pathsNode("inside", inside) + pathsNode("outside", outside)
	scanner := writeScanner("notes.txt", "out/a.txt", "stray.txt", "x/y.txt")
	got := runWorkspace(t, workspaceGraph(t, "{mode: audit}", nodes), &recordingExecutor{}, scanner, namedWorkTrees{inside: true})
	if got.result.State != run.RunSucceeded {
		t.Fatalf("run = %s, want succeeded: audit blocks nothing", got.result.State)
	}
	for id, want := range map[string]string{"inside": events.PolicyStateDetected, "outside": events.PolicyStateUnobserved} {
		permissions := evaluatedOf(t, got.events, id)
		if p := permissions[events.PolicyPermissionPathsWrite]; p.State != want || p.Applied {
			t.Errorf("%s paths_write = %+v, want %s", id, p, want)
		}
		if p := permissions[events.PolicyPermissionNetwork]; p.State != events.PolicyStateUnobserved || p.Applied {
			t.Errorf("%s network = %+v, want unobserved", id, p)
		}
	}
	violations := violationsOf(got.events, "inside")
	if len(violations) != 1 || violations[0].Permission != events.PolicyPermissionPathsWrite || violations[0].Reason != events.PolicyReasonOutOfScopeWrite ||
		violations[0].Outcome != events.PolicyOutcomeRecorded || !slices.Equal(violations[0].Evidence, []string{"stray.txt", "x/y.txt"}) {
		t.Fatalf("inside violations = %+v, want one recorded out_of_scope_write naming stray.txt and x/y.txt", violations)
	}
	if violations := violationsOf(got.events, "outside"); len(violations) != 0 {
		t.Fatalf("an unobserved node recorded %+v", violations)
	}
	if begins, _ := scanner.counts(); begins != 1 {
		t.Fatalf("windows opened = %d, want one, for the detected node only", begins)
	}
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	options.Policy = runtime.PolicyOptions{Mode: graph.PolicyModeEnforce, Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: namedWorkTrees{inside: true}, Paths: absoluteRoots{}}
	_, err := runtime.Run(context.Background(), workspaceGraph(t, "{mode: audit}", nodes), nil, &recordingExecutor{}, options)
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || len(sink) != 0 {
		t.Fatalf("enforce err = %v with %d events, want a preflight error and no event", err, len(sink))
	}
	var messages []string
	for _, diagnostic := range preflight.Diagnostics.Diagnostics {
		messages = append(messages, diagnostic.Code+": "+diagnostic.Message)
	}
	for _, want := range []string{`node "inside": permission paths_write cannot be enforced`, `node "inside": permission network cannot be enforced`, `node "outside": permission paths_write cannot be enforced`} {
		if !strings.Contains(strings.Join(messages, "\n"), "policy_unenforceable: "+want) {
			t.Errorf("diagnostics = %q, want %q", messages, want)
		}
	}
}

// Requirement 18 and criterion 16: a path that spells the secret value (a file
// named after it) never reaches policy_violation evidence, for either a secret
// or an out-of-scope write violation.
//
// roadmap: F3.9-AC11
func TestPolicyViolationEvidenceHoldsNoSecretValue(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	named := deliveredCanary + ".txt"
	node := "  a:\n    type: shell\n    config: {command: /bin/true, cwd: " + root + ", secret_env: {GH_TOKEN: gh_token}, policy: {paths: {write: [\"out/**\"]}}}\n"
	scanner := &fakeScanner{report: secrets.ScanReport{Changed: []string{named}, Findings: []secrets.ScanFinding{{Path: named, Secret: "gh_token"}}}}
	got := runWorkspace(t, workspaceGraph(t, "{mode: audit}", node), &recordingExecutor{}, scanner, namedWorkTrees{root: true})
	violations := violationsOf(got.events, "a")
	if len(violations) != 2 {
		t.Fatalf("violations = %+v, want a secrets and a paths_write violation", violations)
	}
	for _, violation := range violations {
		if len(violation.Evidence) != 1 || strings.Contains(violation.Evidence[0], deliveredCanary) {
			t.Errorf("evidence = %q, want the one path with the value redacted", violation.Evidence)
		}
	}
	got.requireNoSecretForms(t, deliveredCanary)
}
