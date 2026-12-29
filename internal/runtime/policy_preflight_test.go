package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// callLog records the order of the policy pipeline's observable steps.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(call string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.calls) == 0 || l.calls[len(l.calls)-1] != call {
		l.calls = append(l.calls, call)
	}
}

func (l *callLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.calls...)
}

// fakeProber is a hand-written fake of the permissions.Prober port.
type fakeProber struct {
	facts permissions.Facts
	log   *callLog
}

func (p fakeProber) Probe(context.Context) (permissions.Facts, error) {
	if p.log != nil {
		p.log.add("probe")
	}
	return p.facts, nil
}

// anyWorkTree is a WorkTreeProber that finds a Git work tree everywhere.
type anyWorkTree struct{}

func (anyWorkTree) WorkTreeRoot(context.Context, string) bool { return true }

// loggedResolver records that a secret was read, then delegates.
type loggedResolver struct {
	*fakeResolver
	log *callLog
}

func (r loggedResolver) Resolve(ctx context.Context, ref secrets.Ref) (secrets.Value, error) {
	r.log.add("resolve")
	return r.fakeResolver.Resolve(ctx, ref)
}

// testRoots resolves paths on the real filesystem, like the host adapter, for
// paths that exist; a missing path is returned absolute and unchanged.
type testRoots struct{}

func (testRoots) Resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved, nil
	}
	return absolute, nil
}

// withPolicy gives node id a config.policy and returns the definition.
func withPolicy(def *graph.Definition, id string, policy map[string]any) *graph.Definition {
	node := def.Nodes[id]
	config := map[string]any{}
	for key, value := range node.Config {
		config[key] = value
	}
	config["policy"] = policy
	node.Config = config
	def.Nodes[id] = node
	return def
}

func policyOptions(resolver SecretResolver, sink *persisted, mode graph.PolicyMode, facts permissions.Facts) Options {
	options := sink.options(resolver)
	options.Policy = PolicyOptions{Mode: mode, Prober: fakeProber{facts: facts}, WorkTrees: anyWorkTree{}, Paths: testRoots{}}
	return options
}

func policyEvents(t *testing.T, all []events.Event) map[string]events.PolicyEvaluatedPayload {
	t.Helper()
	out := map[string]events.PolicyEvaluatedPayload{}
	for _, e := range all {
		if e.Type != events.PolicyEvaluated {
			continue
		}
		if _, twice := out[e.NodeID]; twice {
			t.Fatalf("node %s has two policy_evaluated events", e.NodeID)
		}
		out[e.NodeID] = e.Payload.(events.PolicyEvaluatedPayload)
	}
	return out
}

func runPolicyGraph(t *testing.T, def *graph.Definition, options Options) []events.Event {
	t.Helper()
	result, err := Run(context.Background(), def, nil, newReceiver(), options)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return result.Events
}

// launchingReceiver takes the launcher rules an enforced paths.write needs.
type launchingReceiver struct{ *receiverExecutor }

func (launchingReceiver) EnforcesLaunch(string) bool { return true }

func (r launchingReceiver) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, _ ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	values, err := r.ExecuteNode(ctx, id, n, in)
	return values, nil, err
}

func requirePolicyPreflight(t *testing.T, def *graph.Definition, options Options, sink *persisted, exec *receiverExecutor, want ...string) []graph.Diagnostic {
	t.Helper()
	_, err := Run(context.Background(), def, nil, exec, options)
	diagnostics := preflightDiagnostics(t, err)
	if got := diagnosticCodes(diagnostics); !reflect.DeepEqual(got, want) {
		t.Fatalf("codes = %v, want %v", got, want)
	}
	if sink.n.Load() != 0 || exec.runCount() != 0 {
		t.Fatalf("a failed policy preflight emitted %d events and ran %d nodes", sink.n.Load(), exec.runCount())
	}
	return diagnostics
}

// Requirement 9 and acceptance map A1: probe, then resolution of the admitted
// secrets, then the report, all before run_started; a denied grant is never read.
func TestPolicyPipelineOrderBeforeRunStarted(t *testing.T) {
	log := &callLog{}
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "off"})
	options := (&persisted{}).options(loggedResolver{ghResolver(), log})
	options.Persist = func(e events.Event) error { log.add(string(e.Type)); return nil }
	options.Policy = PolicyOptions{Prober: fakeProber{log: log}, Paths: testRoots{},
		Report: func(permissions.Report) error { log.add("report"); return nil }}
	runPolicyGraph(t, def, options)
	if got := log.list(); len(got) < 4 || !reflect.DeepEqual(got[:4], []string{"probe", "resolve", "report", string(events.RunStarted)}) {
		t.Fatalf("pipeline order = %v", got)
	}

	denied := &callLog{}
	options.SecretResolver = loggedResolver{ghResolver(), denied}
	options.Policy.Mode = graph.PolicyModeEnforce
	options.Policy.Report = func(permissions.Report) error { denied.add("report"); return nil }
	options.Persist = func(e events.Event) error { denied.add(string(e.Type)); return nil }
	if _, err := Run(context.Background(), ghDefinition(), nil, newReceiver(), options); err == nil {
		t.Fatal("enforce mode admitted a secret on a node without declared network")
	}
	if got := denied.list(); len(got) != 0 {
		t.Fatalf("a denied grant must not be read, reported or recorded: %v", got)
	}
}

// cancellingWorkTree is hung up while it is asked, so it observes nothing.
type cancellingWorkTree struct{ cancel context.CancelFunc }

func (c cancellingWorkTree) WorkTreeRoot(context.Context, string) bool { c.cancel(); return false }

// A preflight cancelled during the Git probe reports the cancel, not a policy
// refusal with advice that does not apply (#455).
func TestCancelDuringTheWorkTreeProbeIsNotAPolicyRefusal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	options := policyOptions(ghResolver(), &persisted{}, graph.PolicyModeEnforce, permissions.Facts{GitEvidence: true})
	options.Policy.WorkTrees = cancellingWorkTree{cancel}
	_, err := Run(ctx, withPolicy(ghDefinition(), "a", map[string]any{"network": "on"}), nil, newReceiver(), options)
	var refused *run.PreflightError
	if !errors.Is(err, context.Canceled) || errors.As(err, &refused) {
		t.Fatalf("err = %v, want only context.Canceled", err)
	}
}

// A cancel during the same probe of a run that nothing refuses is recorded by
// the run itself: it starts, ends cancelled and executes no node (#455).
func TestCancelDuringTheWorkTreeProbeOfAnAuditRunIsRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink, exec := &persisted{}, newReceiver()
	options := policyOptions(nil, sink, graph.PolicyModeAudit, permissions.Facts{GitEvidence: true})
	options.Policy.WorkTrees = cancellingWorkTree{cancel}
	def := withPolicy(secretDefinition(nil, map[string]map[string]string{"a": nil}), "a", map[string]any{"paths": map[string]any{"write": []any{"out/**"}}})
	result, err := Run(ctx, def, nil, exec, options)
	if err != nil || result.State != run.RunCancelled {
		t.Fatalf("state = %q, err = %v, want a cancelled run", result.State, err)
	}
	if sink.n.Load() == 0 || exec.runs.Load() != 0 {
		t.Fatalf("events = %d, executions = %d, want recorded events and no execution", sink.n.Load(), exec.runs.Load())
	}
}

// Acceptance map A2: in enforce a node holding a secret must declare network.
func TestEnforceSecretWithoutDeclaredNetworkFailsPreflight(t *testing.T) {
	sink, exec, resolver := &persisted{}, newReceiver(), ghResolver()
	def := withPolicy(ghDefinition(), "a", map[string]any{"commands": []any{"true"}})
	def.Policy = graph.PolicyConfig{"mode": "audit"}
	options := policyOptions(resolver, sink, graph.PolicyModeEnforce, permissions.Facts{GitEvidence: true})
	options.Policy.Mechanisms = permissions.Mechanisms{ShellLauncherChecks: true}
	diagnostics := requirePolicyPreflight(t, def, options, sink, exec, "policy_secret_network_undeclared", "secret_policy_denied")
	if diagnostics[0].Location.Path != "nodes.a.config.policy.network" || !strings.Contains(diagnostics[1].Message, `"gh_token"`) {
		t.Errorf("diagnostics must name the key and the secret: %+v", diagnostics)
	}
	if resolver.callCount() != 0 {
		t.Error("a denied secret was resolved")
	}

	declared := withPolicy(ghDefinition(), "a", map[string]any{"network": "on"})
	evaluated := policyEvents(t, runPolicyGraph(t, declared, policyOptions(ghResolver(), &persisted{}, graph.PolicyModeEnforce, permissions.Facts{GitEvidence: true})))
	if payload := evaluated["a"]; payload.Mode != "enforce" || !payload.Applied || len(payload.Secrets) != 1 || !payload.Secrets[0].Resolved {
		t.Fatalf("declared network on admits the secret: %+v", payload)
	}
}

// Acceptance map row 15: a grant the policy does not admit is never resolved
// and never delivered; the run fails preflight with secret_policy_denied.
func TestSecretNotAdmittedByPolicyNeverReachesEnvironment(t *testing.T) {
	for name, tc := range map[string]struct {
		policy map[string]any
		want   []string
	}{
		"undeclared network":      {map[string]any{"paths": map[string]any{"write": []any{}}}, []string{"policy_unenforceable", "policy_secret_network_undeclared", "secret_policy_denied"}},
		"unenforceable shell off": {map[string]any{"network": "on", "shell": "off"}, []string{"policy_unenforceable", "secret_policy_denied"}},
	} {
		t.Run(name, func(t *testing.T) {
			sink, exec, resolver := &persisted{}, newReceiver(), ghResolver()
			options := policyOptions(resolver, sink, graph.PolicyModeEnforce, permissions.Facts{GitEvidence: true})
			diagnostics := requirePolicyPreflight(t, withPolicy(ghDefinition(), "a", tc.policy), options, sink, exec, tc.want...)
			if resolver.callCount() != 0 {
				t.Error("a denied secret was resolved")
			}
			encoded, _ := json.Marshal(diagnostics)
			if strings.Contains(string(encoded), secretCanary) || strings.Contains(string(encoded), "GITHUB_TOKEN") {
				t.Errorf("diagnostics hold the value or the variable behind the reference: %s", encoded)
			}
		})
	}
}

// Acceptance map row 6 and requirement 10: without the Landlock helper a Shell
// paths.write cannot be prevented, whatever the probe says, so enforce fails
// preflight naming the node, the permission and the remedy, and nothing runs.
//
// roadmap: F3.9-AC1
func TestEnforceShellPathsWriteWithoutMechanismFailsPreflight(t *testing.T) {
	for name, facts := range map[string]permissions.Facts{"landlock reported": {Landlock: true, GitEvidence: true}, "nothing available": {}} {
		t.Run(name, func(t *testing.T) {
			sink, exec := &persisted{}, newReceiver()
			def := withPolicy(definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/bin/true"}}}), "a",
				map[string]any{"paths": map[string]any{"write": []any{"out/**"}}})
			diagnostics := requirePolicyPreflight(t, def, policyOptions(nil, sink, graph.PolicyModeEnforce, facts), sink, exec, "policy_unenforceable")
			d := diagnostics[0]
			if d.Location.NodeID != "a" || d.Location.Path != "nodes.a.config.policy.paths.write" ||
				!strings.Contains(d.Message, "paths_write") || !strings.Contains(d.Suggestion, "where a Shell step writes") {
				t.Fatalf("diagnostic must name node, permission and remedy: %+v", d)
			}
		})
	}
}

// Owner decisions D2=A of #376 and D2=A of #407: until T6 enables the launcher
// check together with policy_blocked, Shell shell and commands are
// unenforceable in enforce mode and never applied.
func TestEnforceShellLauncherKeysAreUnenforceableBeforeLauncherChecks(t *testing.T) {
	for _, policy := range []map[string]any{{"shell": "off"}, {"commands": []any{"true"}}} {
		sink, exec := &persisted{}, newReceiver()
		def := withPolicy(definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/bin/true"}}}), "a", policy)
		diagnostics := requirePolicyPreflight(t, def, policyOptions(nil, sink, graph.PolicyModeEnforce, permissions.Facts{}), sink, exec, "policy_unenforceable")
		if !strings.Contains(diagnostics[0].Suggestion, "which programs a step starts") {
			t.Errorf("remedy must name the launcher check: %+v", diagnostics[0])
		}
	}
}

// Acceptance map row 13 at run level: an audit run records every permission's
// state and never claims one is applied, even where the machine could.
func TestAuditRunRecordsNoAppliedPermission(t *testing.T) {
	def := withPolicy(definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/bin/true"}}}), "a",
		map[string]any{"paths": map[string]any{"write": []any{"out/**"}}, "network": "off", "shell": "off", "commands": []any{"true"}})
	options := policyOptions(nil, &persisted{}, graph.PolicyModeAudit, permissions.Facts{Landlock: true, UserNamespaces: true, GitEvidence: true})
	options.Policy.Mechanisms = permissions.Mechanisms{ShellLauncherChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true}
	payload := policyEvents(t, runPolicyGraph(t, def, options))["a"]
	if payload.Mode != "audit" || payload.Applied || len(payload.Permissions) != 4 {
		t.Fatalf("payload = %+v", payload)
	}
	for _, p := range payload.Permissions {
		want := events.PolicyStatePrevented
		switch p.Name {
		case events.PolicyPermissionPathsWrite:
			want = events.PolicyStateDetected // audit confines no write, it reads the files afterwards
		case events.PolicyPermissionNetwork:
			want = events.PolicyStateUnobserved // audit takes no network away and sees no connection
		}
		if p.Applied || !p.Requested || p.State != want {
			t.Errorf("audit permission %+v: want requested, state %s, not applied", p, want)
		}
	}
}

// Acceptance map A11: one policy_evaluated per node run, after node_started and
// before anything else of that node run, carrying its own secrets section.
func TestPolicyEvaluatedCarriesSecretsSectionOnce(t *testing.T) {
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "off"})
	all := runPolicyGraph(t, def, policyOptions(ghResolver(), &persisted{}, graph.PolicyModeAudit, permissions.Facts{}))
	evaluated := policyEvents(t, all)
	want := []events.PolicySecret{{Name: "gh_token", Provider: "env", Env: "GH_TOKEN", Resolved: true}}
	if got := evaluated["a"]; !reflect.DeepEqual(got.Secrets, want) || got.RedactionValues == 0 {
		t.Fatalf("a: secrets %+v, redaction count %d", got.Secrets, got.RedactionValues)
	}
	if got := evaluated["sibling"]; got.Secrets == nil || len(got.Secrets) != 0 || len(got.Permissions) != 4 {
		t.Fatalf("sibling: %+v", got)
	}
	for i, e := range all {
		if e.Type == events.PolicyEvaluated && (i == 0 || all[i-1].Type != events.NodeStarted || all[i-1].NodeRunID != e.NodeRunID) {
			t.Fatalf("policy_evaluated of %s does not directly follow its node_started", e.NodeID)
		}
	}
}

// "Emission": a graph with secrets and no policy records, for each node run
// holding a grant only, the secrets section alone in audit mode.
func TestSecretsOnlyGraphEmitsAuditPolicyEvaluated(t *testing.T) {
	log := &callLog{}
	options := policyOptions(ghResolver(), &persisted{}, "", permissions.Facts{})
	options.Policy.Report = func(r permissions.Report) error { log.add("report:" + r.Mode); return nil }
	evaluated := policyEvents(t, runPolicyGraph(t, ghDefinition(), options))
	payload, ok := evaluated["a"]
	if len(evaluated) != 1 || !ok {
		t.Fatalf("want one policy_evaluated for the node with a grant, got %v", evaluated)
	}
	if payload.Mode != "audit" || payload.Applied || len(payload.Permissions) != 0 || len(payload.Secrets) != 1 || payload.ScopeRootKind != events.PolicyRootCWD {
		t.Fatalf("payload = %+v", payload)
	}
	if got := log.list(); !reflect.DeepEqual(got, []string{"report:audit"}) {
		t.Fatalf("report = %v", got)
	}
}

// Criterion 1: neither policy nor secrets means no probe, no report and no
// policy event, whatever mode the runner chose.
func TestRunWithoutPolicyEmitsNoPolicyEvents(t *testing.T) {
	for _, mode := range []graph.PolicyMode{"", graph.PolicyModeEnforce} {
		log := &callLog{}
		def := definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/bin/true"}}})
		def.Policy = graph.PolicyConfig{"human_gate_at": "L3"}
		options := policyOptions(nil, &persisted{}, mode, permissions.Facts{})
		options.Policy.Prober = fakeProber{log: log}
		options.Policy.Report = func(permissions.Report) error { log.add("report"); return nil }
		if evaluated := policyEvents(t, runPolicyGraph(t, def, options)); len(evaluated) != 0 || len(log.list()) != 0 {
			t.Fatalf("mode %q: events %v, calls %v", mode, evaluated, log.list())
		}
	}
}

// Acceptance map A12: an enforce failure emits nothing, shows no report and
// reads no secret.
func TestEnforcePreflightFailureEmitsNoEvents(t *testing.T) {
	sink, exec, resolver := &persisted{}, newReceiver(), ghResolver()
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "off"})
	def.Policy = graph.PolicyConfig{"mode": "enforce"}
	options := policyOptions(resolver, sink, graph.PolicyModeAudit, permissions.Facts{UserNamespaces: true, GitEvidence: true})
	options.Policy.Report = func(permissions.Report) error { t.Error("report shown for a failed preflight"); return nil }
	requirePolicyPreflight(t, def, options, sink, exec, "policy_unenforceable", "secret_policy_denied")
	if resolver.callCount() != 0 {
		t.Error("a failed policy preflight read a secret")
	}
}

// Acceptance map A4b (F3.8 criterion 10, enforce variant).
func TestPreflightSecretAmbientBypassEnforce(t *testing.T) {
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "on"})
	def.Policy = graph.PolicyConfig{"mode": "enforce"}
	def.Nodes["sibling"] = graph.NodeDefinition{Type: "shell", Config: map[string]any{"command": "/bin/true", "env_allowlist": []any{"GITHUB_TOKEN"}}}
	sink, exec, resolver := &persisted{}, newReceiver(), ghResolver()
	requirePolicyPreflight(t, def, policyOptions(resolver, sink, graph.PolicyModeEnforce, permissions.Facts{}), sink, exec, "E_SECRET_AMBIENT_BYPASS")
	if resolver.callCount() != 0 {
		t.Error("a statically invalid graph read a secret")
	}
}

// escapingWorkspace makes a workspace whose "out" entry is a symbolic link
// leaving it and whose "inside" entry is a real directory.
func escapingWorkspace(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	workspace, outside := filepath.Join(base, "workspace"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(workspace, "inside"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return workspace
}

func writeGraph(workspace, pattern string) *graph.Definition {
	return withPolicy(definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: map[string]any{"command": "/bin/true", "cwd": workspace}}}), "a",
		map[string]any{"paths": map[string]any{"write": []any{pattern}}})
}

// Acceptance map A9: in enforce mode a paths.write pattern whose directory is
// a symbolic link leaving the node's cwd fails preflight; the same pattern on
// a real directory passes. The write mechanism is built here so that the root
// is the only finding.
func TestPolicyRootEscapingThroughSymlinkFailsPreflight(t *testing.T) {
	workspace := escapingWorkspace(t)
	enforce := func(sink *persisted) Options {
		options := policyOptions(nil, sink, graph.PolicyModeEnforce, permissions.Facts{Landlock: true})
		options.Policy.Mechanisms = permissions.Mechanisms{ShellWriteConfinement: true}
		return options
	}
	sink, exec := &persisted{}, newReceiver()
	requirePolicyPreflight(t, writeGraph(workspace, "out/**"), enforce(sink), sink, exec, "policy_root_escapes")
	if _, err := Run(context.Background(), writeGraph(workspace, "inside/**"), nil, launchingReceiver{newReceiver()}, enforce(&persisted{})); err != nil {
		t.Fatalf("run: %v", err)
	}
}

// Owner decision 2026-12-22 on PR #401: in audit mode an escaping root blocks
// nothing. The node runs, its paths_write is recorded unenforceable and not
// applied, and the report carries a policy_root_escapes warning.
func TestPolicyRootEscapingInAuditIsOnlyAWarning(t *testing.T) {
	workspace := escapingWorkspace(t)
	var shown *permissions.Report
	options := policyOptions(nil, &persisted{}, graph.PolicyModeAudit, permissions.Facts{Landlock: true, GitEvidence: true})
	options.Policy.Mechanisms = permissions.Mechanisms{ShellWriteConfinement: true}
	options.Policy.Report = func(report permissions.Report) error { shown = &report; return nil }
	payload := policyEvents(t, runPolicyGraph(t, writeGraph(workspace, "out/**"), options))["a"]
	var write *events.PolicyPermission
	for i := range payload.Permissions {
		if payload.Permissions[i].Name == events.PolicyPermissionPathsWrite {
			write = &payload.Permissions[i]
		}
	}
	if write == nil || !write.Requested || write.State != events.PolicyStateUnenforceable || write.Applied {
		t.Errorf("paths_write = %+v, want requested, unenforceable and not applied", write)
	}
	if shown == nil || len(shown.Nodes) != 1 || len(shown.Nodes[0].Warnings) != 1 || shown.Nodes[0].Warnings[0].Code != "policy_root_escapes" {
		t.Fatalf("report = %+v, want one policy_root_escapes warning", shown)
	}
	if strings.Contains(shown.Nodes[0].Warnings[0].Message, workspace) {
		t.Errorf("warning quotes a path: %q", shown.Nodes[0].Warnings[0].Message)
	}
}

// Acceptance map A9: the Shell cwd root is recorded absolute, resolved against
// the runner's directory when relative or absent.
func TestPolicyEvaluatedRecordsAbsoluteShellRoot(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	runner, _ := testRoots{}.Resolve(cwd)
	for cwdConfig, want := range map[string]string{"": runner, "testdata": filepath.Join(runner, "testdata")} {
		config := map[string]any{"command": "/bin/true"}
		if cwdConfig != "" {
			config["cwd"] = cwdConfig
		}
		def := withPolicy(definition(map[string]graph.NodeDefinition{"a": {Type: "shell", Config: config}}), "a", map[string]any{"network": "on"})
		payload := policyEvents(t, runPolicyGraph(t, def, policyOptions(nil, &persisted{}, "", permissions.Facts{})))["a"]
		if payload.ScopeRootKind != events.PolicyRootCWD || payload.ScopeRoot != want {
			t.Errorf("cwd %q: root %s %q, want %q", cwdConfig, payload.ScopeRootKind, payload.ScopeRoot, want)
		}
	}
}

// Acceptance map row 16: no recorded policy fact carries a secret value, and a
// scope root holding a redacted value is not recorded.
//
// roadmap: F3.9-AC11
func TestPolicyEventsHoldNoSecretValue(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "dir-"+secretCanary)
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "off"})
	node := def.Nodes["a"]
	node.Config["cwd"] = cwd
	options := policyOptions(ghResolver(), &persisted{}, graph.PolicyModeAudit, permissions.Facts{})
	all := runPolicyGraph(t, def, options)
	encoded, _ := json.Marshal(all)
	for _, form := range secrets.Forms(secretCanary) {
		if strings.Contains(string(encoded), string(form)) {
			t.Fatalf("events hold secret text %q", form)
		}
	}
	if payload := policyEvents(t, all)["a"]; payload.ScopeRoot != "" || len(payload.Secrets) != 1 {
		t.Fatalf("payload = %+v", payload)
	}
}

// Acceptance map row 16: the permissions report shown before run_started holds
// no secret value either, even when a declared pattern contains one.
//
// roadmap: F3.9-AC11
func TestPermissionsReportHoldsNoSecretValue(t *testing.T) {
	def := withPolicy(ghDefinition(), "a", map[string]any{"network": "off", "paths": map[string]any{"write": []any{"dir-" + secretCanary + "/**"}}})
	options := policyOptions(ghResolver(), &persisted{}, graph.PolicyModeAudit, permissions.Facts{})
	var shown *permissions.Report
	options.Policy.Report = func(report permissions.Report) error { shown = &report; return nil }
	all := runPolicyGraph(t, def, options)
	reportJSON, _ := json.Marshal(shown)
	eventsJSON, _ := json.Marshal(all)
	if shown == nil {
		t.Fatal("no report shown")
	}
	for _, form := range secrets.Forms(secretCanary) {
		if strings.Contains(string(reportJSON), string(form)) || strings.Contains(string(eventsJSON), string(form)) {
			t.Fatalf("report or events hold secret text %q", form)
		}
	}
}

// Requirement 5 with F3.1c: an isolated Shell node, like an isolated Agent,
// anchors its patterns in its worktree, whose path is not known at preflight.
func TestIsolatedShellScopeRootIsTheWorktree(t *testing.T) {
	for nodeType, config := range map[string]map[string]any{
		nodeTypeShell: {"command": "/bin/true", "isolation": "worktree"},
		nodeTypeAgent: {"workspace": "/", "isolation": "worktree"},
	} {
		kind, root, fault := scopeRoot(graph.NodeDefinition{Type: nodeType, Config: config}, permissions.NodeReport{ID: "a", Type: nodeType}, testRoots{})
		if kind != events.PolicyRootWorktree || root != "" || fault != nil {
			t.Errorf("%s: kind %q root %q fault %v, want worktree with no root", nodeType, kind, root, fault)
		}
	}
}
