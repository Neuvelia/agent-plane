package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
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
}

// preflightPolicy evaluates the policy, probes the platform, decides each
// permission's enforcement state, checks the scope roots and admits or denies
// the secret grants, in that order. A denied grant, an unenforceable
// permission in enforce mode or an escaping root is a preflight error, so no
// secret is read and no event is written for such a run.
func preflightPolicy(ctx context.Context, definition *graph.Definition, plan graph.SecretPlan, options PolicyOptions) (policyPreparation, error) {
	declared := graph.DeclaresExecutionPolicy(definition)
	if !declared && plan.Empty() {
		return policyPreparation{}, nil
	}
	facts := permissions.ProbeFacts(ctx, options.Prober)
	report, err := permissions.BuildForRunner(definition, options.Mode, facts, options.Mechanisms)
	if err != nil {
		return policyPreparation{}, err
	}
	evaluated, faults := evaluateNodes(definition, plan, report, options.Paths, declared)
	faults = append(faults, permissions.Admit(report).Faults...)
	if len(faults) > 0 {
		return policyPreparation{}, policyFailure(definition.ID, faults)
	}
	return policyPreparation{report: &report, evaluated: evaluated}, nil
}

// evaluateNodes builds the policy_evaluated payload of every node that gets
// one: each Shell and Agent node when the graph declares a policy, otherwise
// only the nodes holding a secret, with their secrets section alone
// ("Emission"). Roots of declared paths.write are checked here.
func evaluateNodes(definition *graph.Definition, plan graph.SecretPlan, report permissions.Report, paths PathResolver, declared bool) (map[string]events.PolicyEvaluatedPayload, []permissions.Fault) {
	evaluated := map[string]events.PolicyEvaluatedPayload{}
	var faults []permissions.Fault
	for _, node := range report.Nodes {
		if !declared && len(plan.Grants[node.ID]) == 0 || node.Type != nodeTypeShell && node.Type != nodeTypeAgent {
			continue
		}
		payload := events.PolicyEvaluatedPayload{Mode: report.Mode, Applied: report.Mode == events.PolicyModeEnforce, Permissions: []events.PolicyPermission{}, Secrets: policySecrets(plan, node.ID)}
		if declared {
			payload.Permissions = eventPermissions(node.Permissions)
		}
		var fault *permissions.Fault
		payload.ScopeRootKind, payload.ScopeRoot, fault = scopeRoot(definition.Nodes[node.ID], node, paths)
		if fault != nil {
			fault.Node, fault.Path = node.ID, "nodes."+node.ID+".config.policy.paths.write"
			fault.Message = fmt.Sprintf("node %q: %s", node.ID, fault.Message)
			faults = append(faults, *fault)
		}
		evaluated[node.ID] = payload
	}
	return evaluated, faults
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
// Agent workspace, or the F3.1 worktree, whose path exists only once the node
// starts and is therefore not recorded here. Each declared pattern must stay
// inside the root after symbolic links are resolved; the worktree is a
// checkout of the workspace, so its patterns are checked there.
func scopeRoot(node graph.NodeDefinition, reported permissions.NodeReport, paths PathResolver) (string, string, *permissions.Fault) {
	kind, base := events.PolicyRootCWD, configText(node.Config, "cwd")
	if reported.Type == nodeTypeAgent {
		kind, base = events.PolicyRootWorkspace, configText(node.Config, "workspace")
		if node.Config["isolation"] == "worktree" {
			kind = events.PolicyRootWorktree
		}
	}
	rules := declaredWriteRules(reported)
	if paths == nil {
		return kind, policyScopeRootUnavailable, rootFault(len(rules) > 0, "its scope root cannot be resolved by this runner")
	}
	root, err := paths.Resolve(base)
	if err != nil {
		return kind, policyScopeRootUnavailable, rootFault(len(rules) > 0, "its scope root cannot be resolved")
	}
	if escaping := escapingRule(paths, root, rules); escaping {
		return kind, policyScopeRootUnavailable, rootFault(true, "a paths.write pattern leaves its scope root through a symbolic link")
	}
	if kind == events.PolicyRootWorktree {
		return kind, policyScopeRootUnavailable, nil
	}
	return kind, root, nil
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

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func rootFault(failing bool, detail string) *permissions.Fault {
	if !failing {
		return nil
	}
	return &permissions.Fault{Code: codePolicyRootEscapes, Message: detail,
		Suggestion: "point paths.write at directories inside the node's cwd or workspace that are not symbolic links leaving it"}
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
// text may hold a redacted value. Each payload is validated here so that
// emission can never fail.
func (p policyPreparation) finishPolicy(graphID string, template *logRedactor) error {
	for id, payload := range p.evaluated {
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
