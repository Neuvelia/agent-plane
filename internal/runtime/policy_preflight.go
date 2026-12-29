package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// PolicyOptions configures the policy stage of the run preflight (F3.9a T4,
// requirement 9). The zero value is a runner in audit mode on a machine with
// no enforcement: a graph that declares no policy and assigns no secret never
// reaches any of it.
type PolicyOptions struct {
	// Mode is the mode the runner chose (`--policy-mode`); a graph can raise
	// it and never lower it (requirement 4). Empty means audit.
	Mode graph.PolicyMode
	// Prober reports platform facts. Nil, or a probe that fails, means nothing
	// is available, so no state is ever assumed enforced.
	Prober permissions.Prober
	// Mechanisms names the enforcement this build implements.
	Mechanisms permissions.Mechanisms
	// WorkTrees tells which nodes write in a Git work tree, where a Shell
	// node's paths.write is detected in audit mode (criterion A15). Nil
	// observes nothing but isolated nodes: such writes are unobserved.
	WorkTrees permissions.WorkTreeProber
	// Paths resolves policy scope roots on the runner's filesystem. Nil
	// records no root, and a node that declares paths.write then fails
	// preflight because its root cannot be checked.
	Paths PathResolver
	// Report receives the permissions report as the last preflight step,
	// before run_started, for a graph with a policy or secrets. Nil shows
	// nothing; an error stops the run before it starts.
	Report func(permissions.Report) error
}

// PathResolver resolves a directory against the runner's working directory
// and through every symbolic link of its existing prefix, returning an
// absolute path. An empty path is the runner's working directory.
type PathResolver interface {
	Resolve(path string) (string, error)
}

// Preflight codes of the policy stage that permissions does not own.
const (
	codePolicyRootEscapes      = "policy_root_escapes"
	codePolicyUnrepresentable  = "policy_record_unrepresentable"
	policyRedactedValue        = "<redacted>"
	policyScopeRootUnavailable = ""
)

// policyPreparation is the product of the policy stage. The zero value means
// the graph declares no policy and assigns no secret: no report, no event.
type policyPreparation struct {
	report    *permissions.Report
	evaluated map[string]events.PolicyEvaluatedPayload
	// launch holds the launcher rules of each Shell node, and of each node with
	// a test_command Gate, that has any (T6a, F3.9 requirement 12).
	launch map[string]LaunchRestrictions
	// writes holds the paths.write rules of each node whose writes audit mode
	// records over its scan window (T6b and T7, criteria A15 and A19).
	writes map[string]scope.Rules
	// contained holds the paths.write rules of each isolated Agent node of an
	// enforce-mode run (T7, requirement 15).
	contained map[string]scope.Rules
}

// preflightPolicy evaluates the policy, probes the platform, decides each
// permission's enforcement state, checks the scope roots and admits or denies
// the secret grants, in that order. A denied grant, an unenforceable
// permission or an escaping root in enforce mode is a preflight error, so no
// secret is read and no event is written for such a run. In audit mode an
// escaping root blocks nothing: it is recorded as a warning (owner decision
// 2026-12-22 on PR #401). idle lists the nodes a resume keeps.
func preflightPolicy(ctx context.Context, definition *graph.Definition, options PolicyOptions, idle []string) (policyPreparation, error) {
	plan := graph.PlanSecrets(definition)
	declared := graph.DeclaresExecutionPolicy(definition)
	if !declared && plan.Empty() {
		return policyPreparation{}, nil
	}
	machine := permissions.Machine{
		Facts: permissions.ProbeFactsFor(ctx, options.Prober, definition), Mechanisms: options.Mechanisms,
		WorkTrees: permissions.ObserveWorkTrees(ctx, definition, options.WorkTrees), Idle: idle,
	}
	report, err := permissions.BuildForRunner(definition, options.Mode, machine)
	if err != nil {
		return policyPreparation{}, err
	}
	roots, faults := admitPolicy(definition, &report, options.Paths)
	if len(faults) > 0 {
		// A cancelled probe answers "nothing observed", so the faults may be
		// false: report the cancel. Without faults the run starts and records it.
		if err := ctx.Err(); err != nil {
			return policyPreparation{}, err
		}
		return policyPreparation{}, policyFailure(definition.ID, faults)
	}
	launch, err := launchPlans(definition, report, roots)
	if err != nil {
		return policyPreparation{}, err
	}
	writes, contained, err := writePlans(definition, report)
	if err != nil {
		return policyPreparation{}, err
	}
	return policyPreparation{report: &report, evaluated: evaluateNodes(plan, report, roots, declared), launch: launch, writes: writes, contained: contained}, nil
}

// admitPolicy resolves the scope roots and returns the faults that stop the
// run: in enforce mode the root findings and permissions.Admit's. In audit mode
// there is none, and a root finding becomes a warning of the report.
func admitPolicy(definition *graph.Definition, report *permissions.Report, paths PathResolver) (map[string]nodeScopeRoot, []permissions.Fault) {
	roots, faults := resolveScopeRoots(definition, *report, paths)
	if report.Mode != events.PolicyModeEnforce {
		warnRootFaults(report, faults)
		faults = nil
	}
	return roots, append(faults, permissions.Admit(*report).Faults...)
}

// AdmitReport applies the run preflight's admission step to a report built for
// a preview (F3.9c): as in a run, audit-mode root findings become warnings of
// the report. It returns the faults that would stop a run, ordered by node as
// the run's diagnostics are; in audit mode there is none.
func AdmitReport(definition *graph.Definition, report *permissions.Report, paths PathResolver) []permissions.Fault {
	_, faults := admitPolicy(definition, report, paths)
	sort.SliceStable(faults, func(i, j int) bool { return faults[i].Node < faults[j].Node })
	return faults
}

// nodeScopeRoot is where a node's paths.write patterns are anchored, as
// policy_evaluated records it.
type nodeScopeRoot struct {
	kind string
	path string
}

// resolveScopeRoots resolves the scope root of every Shell and Agent node and
// checks its declared paths.write patterns (requirement 5).
func resolveScopeRoots(definition *graph.Definition, report permissions.Report, paths PathResolver) (map[string]nodeScopeRoot, []permissions.Fault) {
	roots := map[string]nodeScopeRoot{}
	var faults []permissions.Fault
	for _, node := range report.Nodes {
		if node.Type != nodeTypeShell && node.Type != nodeTypeAgent {
			continue
		}
		kind, root, fault := scopeRoot(definition.Nodes[node.ID], node, paths)
		roots[node.ID] = nodeScopeRoot{kind: kind, path: root}
		if fault != nil {
			fault.Node, fault.Path = node.ID, "nodes."+node.ID+".config.policy.paths.write"
			fault.Message = fmt.Sprintf("node %q: %s", node.ID, fault.Message)
			faults = append(faults, *fault)
		}
	}
	return roots, faults
}

// warnRootFaults turns audit-mode root findings into report warnings: the
// node's paths.write is recorded unenforceable and nothing is blocked.
func warnRootFaults(report *permissions.Report, faults []permissions.Fault) {
	for _, fault := range faults {
		report.WarnUnheldWrites(fault.Node, permissions.Warning{Code: fault.Code, Message: fault.Message + "; audit mode records it and blocks nothing"})
	}
}

// evaluateNodes builds the policy_evaluated payload of every node that gets
// one: each Shell and Agent node when the graph declares a policy, otherwise
// only the nodes holding a secret, with their secrets section alone
// ("Emission").
func evaluateNodes(plan graph.SecretPlan, report permissions.Report, roots map[string]nodeScopeRoot, declared bool) map[string]events.PolicyEvaluatedPayload {
	evaluated := map[string]events.PolicyEvaluatedPayload{}
	for _, node := range report.Nodes {
		if !declared && len(plan.Grants[node.ID]) == 0 || node.Type != nodeTypeShell && node.Type != nodeTypeAgent {
			continue
		}
		root := roots[node.ID]
		payload := events.PolicyEvaluatedPayload{Mode: report.Mode, Applied: report.Mode == events.PolicyModeEnforce, ScopeRootKind: root.kind, ScopeRoot: root.path, Permissions: []events.PolicyPermission{}, Secrets: policySecrets(plan, node.ID)}
		if declared {
			payload.Permissions = eventPermissions(node.Permissions)
		}
		evaluated[node.ID] = payload
	}
	return evaluated
}

// eventPermissions maps the report's permissions to the event's, sorted by name.
func eventPermissions(reported []permissions.Permission) []events.PolicyPermission {
	out := make([]events.PolicyPermission, 0, len(reported))
	for _, p := range reported {
		out = append(out, events.PolicyPermission{Name: p.Name, Requested: p.Request == permissions.RequestRestricted, Value: append([]string{}, p.Value...), State: p.State, Applied: p.Applied})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// policySecrets lists a node's assigned secrets by name, with provider and the
// variable the node receives (the first in name order when one secret is bound
// to several). Resolved is set once resolution succeeded (finishPolicy).
func policySecrets(plan graph.SecretPlan, nodeID string) []events.PolicySecret {
	out := []events.PolicySecret{}
	seen := map[string]bool{}
	for _, grant := range plan.Grants[nodeID] {
		if seen[grant.Secret] {
			continue
		}
		seen[grant.Secret] = true
		out = append(out, events.PolicySecret{Name: grant.Secret, Provider: plan.Refs[grant.Secret].Provider, Env: grant.Variable})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// scopeRoot returns where a node's paths.write patterns are anchored
// (requirement 5): the Shell cwd resolved against the runner's directory, the
// Agent workspace, or the F3.1 worktree of an isolated Agent or Shell (F3.1c),
// whose path exists only once the node starts and is therefore not recorded here. Each declared pattern must stay
// inside the root after symbolic links are resolved; the worktree is a
// checkout of the workspace, so its patterns are checked there.
func scopeRoot(node graph.NodeDefinition, reported permissions.NodeReport, paths PathResolver) (string, string, *permissions.Fault) {
	kind, base := events.PolicyRootCWD, configText(node.Config, "cwd")
	if reported.Type == nodeTypeAgent {
		kind, base = events.PolicyRootWorkspace, configText(node.Config, "workspace")
	}
	// A loop Agent (F3.1) or loop Shell (F3.1c) with isolation, or a node that
	// runs in a view (F3.1b).
	if node.Config["isolation"] == "worktree" || node.Config[graph.WorkspaceViewKey] == graph.WorkspaceViewIntegrated {
		kind = events.PolicyRootWorktree
	}
	rules := declaredWriteRules(reported)
	if paths == nil {
		return kind, policyScopeRootUnavailable, rootFault(len(rules) > 0, "its scope root cannot be resolved by this runner")
	}
	root, err := paths.Resolve(base)
	if err != nil {
		return kind, policyScopeRootUnavailable, rootFault(len(rules) > 0, "its scope root cannot be resolved")
	}
	var fault *permissions.Fault
	if escapingRule(paths, root, rules) {
		fault = rootFault(true, "a paths.write pattern leaves its scope root through a symbolic link")
	}
	if fault == nil && heldByKernel(reported) {
		fault = unholdableRule(paths, root, rules)
	}
	if kind == events.PolicyRootWorktree {
		return kind, policyScopeRootUnavailable, fault
	}
	return kind, root, fault
}

func configText(config map[string]any, key string) string {
	text, _ := config[key].(string)
	return text
}

func declaredWriteRules(reported permissions.NodeReport) []string {
	for _, p := range reported.Permissions {
		if p.Name == events.PolicyPermissionPathsWrite && p.Request == permissions.RequestRestricted {
			return p.Value
		}
	}
	return nil
}

// escapingRule reports whether any normalized rule resolves outside root. A
// rule that cannot be resolved counts as escaping: the check fails closed.
func escapingRule(paths PathResolver, root string, rules []string) bool {
	for _, rule := range rules {
		rel := strings.TrimSuffix(rule, "/")
		if rel == "." {
			continue
		}
		resolved, err := paths.Resolve(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || !within(root, resolved) {
			return true
		}
	}
	return false
}

// heldByKernel reports whether the run confines the node's own writes.
func heldByKernel(reported permissions.NodeReport) bool {
	for _, p := range reported.Permissions {
		if p.Name == events.PolicyPermissionPathsWrite {
			return p.Applied && p.State == events.PolicyStatePrevented
		}
	}
	return false
}

// unholdableRule finds a rule that the launcher would refuse for what exists
// now, so that the run does not start and block after its neighbours ran.
func unholdableRule(paths PathResolver, root string, rules []string) *permissions.Fault {
	const audit = ", or use audit mode, which records the request and does not block"
	switch {
	case linkedRule(paths, root, rules):
		return &permissions.Fault{Code: permissions.CodeUnenforceable, Message: "a paths.write pattern goes through a symbolic link, and a Shell step cannot be held to one",
			Suggestion: "name the directory the link leads to" + audit}
	case fileRule(paths, root, rules):
		return &permissions.Fault{Code: permissions.CodeUnenforceable, Message: "a paths.write pattern names a directory, and something that is not a usable directory has that name",
			Suggestion: "remove or rename it, or name another directory" + audit}
	}
	return nil
}

// fileRule reports whether a rule names something that exists and is not a
// directory. The resolver answers for a path below a directory that exists or
// is missing, and fails for one below a file.
func fileRule(paths PathResolver, root string, rules []string) bool {
	for _, rule := range rules {
		if _, err := paths.Resolve(filepath.Join(root, filepath.FromSlash(rule), ".tarmind-below")); err != nil {
			return true
		}
	}
	return false
}

// linkedRule reports whether a rule that stays inside root goes through a
// symbolic link. The launcher follows none, so such a node would only be
// blocked after its neighbours ran.
func linkedRule(paths PathResolver, root string, rules []string) bool {
	for _, rule := range rules {
		direct := filepath.Join(root, filepath.FromSlash(rule))
		if resolved, err := paths.Resolve(direct); err != nil || resolved != direct {
			return true
		}
	}
	return false
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func rootFault(failing bool, detail string) *permissions.Fault {
	if !failing {
		return nil
	}
	return &permissions.Fault{Code: codePolicyRootEscapes, Message: detail,
		Suggestion: "point paths.write at directories inside the node's cwd or workspace that are not symbolic links leaving it; in audit mode this is only a warning"}
}

func policyFailure(graphID string, faults []permissions.Fault) error {
	diagnostics := make([]graph.Diagnostic, len(faults))
	for i, f := range faults {
		diagnostics[i] = graph.Diagnostic{
			Severity: graph.SeverityError, Code: f.Code, GraphID: graphID, Message: f.Message, Suggestion: f.Suggestion,
			Location: graph.DiagnosticLocation{NodeID: f.Node, Path: f.Path},
		}
	}
	sort.SliceStable(diagnostics, func(i, j int) bool { return diagnostics[i].Location.NodeID < diagnostics[j].Location.NodeID })
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: diagnostics}}
}

// finishPolicy completes the payloads once secrets are resolved and the
// redaction set is built: every listed secret is resolved (a failure stopped
// the run earlier), the redaction set is reported as a count, and no recorded
// text may hold a redacted value, in the events or in the report shown before
// run_started. Each payload is validated here, in node ID order, so that
// emission can never fail and the first failing node is always the same.
func (p policyPreparation) finishPolicy(graphID string, template *logRedactor) error {
	if p.report != nil {
		scrubPolicyReport(p.report, template)
	}
	ids := make([]string, 0, len(p.evaluated))
	for id := range p.evaluated {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		payload := p.evaluated[id]
		for i := range payload.Secrets {
			payload.Secrets[i].Resolved = true
		}
		payload.RedactionValues = uint64(len(template.secrets))
		scrubPolicyPayload(&payload, template)
		if err := payload.Validate(); err != nil {
			return policyFailure(graphID, []permissions.Fault{{
				Code: codePolicyUnrepresentable, Node: id, Path: "nodes." + id + ".config.policy",
				Message:    fmt.Sprintf("node %q: its policy cannot be recorded within the policy_evaluated bounds", id),
				Suggestion: "use fewer or shorter paths.write patterns and commands",
			}})
		}
		p.evaluated[id] = payload
	}
	return nil
}

// scrubPolicyPayload drops a scope root and replaces a value that holds any
// redacted byte string, so policy_evaluated never carries one.
func scrubPolicyPayload(payload *events.PolicyEvaluatedPayload, template *logRedactor) {
	if holdsRedacted(template, payload.ScopeRoot) {
		payload.ScopeRoot = policyScopeRootUnavailable
	}
	for i := range payload.Permissions {
		for j, value := range payload.Permissions[i].Value {
			if holdsRedacted(template, value) {
				payload.Permissions[i].Value[j] = policyRedactedValue
			}
		}
	}
}

// scrubPolicyReport replaces a permission value of the report that holds any
// redacted byte string, as scrubPolicyPayload does for the events.
func scrubPolicyReport(report *permissions.Report, template *logRedactor) {
	for i := range report.Nodes {
		for j := range report.Nodes[i].Permissions {
			values := report.Nodes[i].Permissions[j].Value
			for k, value := range values {
				if holdsRedacted(template, value) {
					values[k] = policyRedactedValue
				}
			}
		}
	}
}

func holdsRedacted(template *logRedactor, text string) bool {
	for _, secret := range template.secrets {
		if strings.Contains(text, string(secret)) {
			return true
		}
	}
	return false
}

// announce hands the report to the runner as the last preflight step.
func (p policyPreparation) announce(report func(permissions.Report) error) error {
	if p.report == nil || report == nil {
		return nil
	}
	if err := report(*p.report); err != nil {
		return fmt.Errorf("show permissions report: %w", err)
	}
	return nil
}

// emitPolicyEvaluated records a node run's policy once, after node_started and
// before its first attempt. Nodes without a payload emit nothing.
func (m *runMachine) emitPolicyEvaluated(id string) {
	payload, ok := m.policy[id]
	if !ok {
		return
	}
	m.appendEvent(events.Event{Type: events.PolicyEvaluated, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: payload})
}
