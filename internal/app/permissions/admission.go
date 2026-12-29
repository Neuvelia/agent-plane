package permissions

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Preflight codes of the policy stage (F3.9 requirements 9 and 10). They are
// diagnostics, not events: an enforce-mode run that draws one never starts.
const (
	CodeUnenforceable           = "policy_unenforceable"
	CodeSecretNetworkUndeclared = "policy_secret_network_undeclared"
	CodeSecretPolicyDenied      = "secret_policy_denied"
)

// Fault is one enforce-mode preflight finding. It names the node, the
// permission or secret and the remedy; it never carries a value of the graph
// beyond node IDs and secret names, which both have a closed grammar.
type Fault struct {
	Code       string
	Node       string
	Path       string
	Message    string
	Suggestion string
}

// Admission is the policy stage's verdict on a report: the enforce-mode
// faults, and the nodes whose secret grants the policy does not admit.
type Admission struct {
	Faults []Fault
	Denied map[string]bool
}

// Admit applies requirements 9 and 10 to a report. In audit mode nothing is
// refused and every grant is admitted. In enforce mode a requested permission
// that this machine can only detect, not observe or not enforce at all is
// policy_unenforceable; a node holding a secret must declare network; and a
// node with either fault has none of its grants admitted (secret_policy_denied,
// one per secret). Nodes are visited in report order, which is ID order.
func Admit(report Report) Admission {
	admission := Admission{Denied: map[string]bool{}}
	if report.Mode != events.PolicyModeEnforce {
		return admission
	}
	for _, node := range report.Nodes {
		faults := nodeFaults(node)
		if len(faults) == 0 {
			continue
		}
		for _, secret := range node.Secrets {
			faults = append(faults, Fault{
				Code: CodeSecretPolicyDenied, Node: node.ID, Path: "nodes." + node.ID + ".config.secret_env",
				Message:    fmt.Sprintf("node %q: secret %q is not delivered because the node fails policy preflight", node.ID, secret),
				Suggestion: "fix the policy findings of this node; nothing is resolved for a denied secret",
			})
		}
		if len(node.Secrets) > 0 {
			admission.Denied[node.ID] = true
		}
		admission.Faults = append(admission.Faults, faults...)
	}
	return admission
}

func nodeFaults(node NodeReport) []Fault {
	var faults []Fault
	networkDeclared := false
	for _, permission := range node.Permissions {
		if permission.Name == events.PolicyPermissionNetwork {
			networkDeclared = permission.Request != RequestUnrestrictedNotDeclared
		}
		if permission.Request != RequestRestricted || applicable(permission.State) {
			continue
		}
		faults = append(faults, Fault{
			Code: CodeUnenforceable, Node: node.ID, Path: policyKeyPath(node.ID, permission.Name),
			Message:    fmt.Sprintf("node %q: permission %s is %s on this machine and cannot be enforced", node.ID, permission.Name, permission.State),
			Suggestion: remedy(node.Type, permission.Name),
		})
	}
	if len(node.Secrets) > 0 && !networkDeclared {
		faults = append(faults, Fault{
			Code: CodeSecretNetworkUndeclared, Node: node.ID, Path: "nodes." + node.ID + ".config.policy.network",
			Message:    fmt.Sprintf("node %q holds a secret and does not declare network", node.ID),
			Suggestion: "declare network: on or network: off for this node (or in policy.defaults)",
		})
	}
	return faults
}

// policyKeyPath is the graph path of a permission's key.
func policyKeyPath(nodeID, permission string) string {
	key := permission
	if permission == events.PolicyPermissionPathsWrite {
		key = "paths.write"
	}
	return "nodes." + nodeID + ".config.policy." + key
}

// remedy says what would make a permission enforceable, following the platform
// matrix and "F3.9a consequences" of the spec. It never claims a mechanism is
// present; audit mode is always the fallback, because it records without blocking.
func remedy(nodeType, permission string) string {
	if nodeType == "agent" {
		switch permission {
		case events.PolicyPermissionPathsWrite:
			return "set isolation: worktree on this node (a loop Agent listed in units), so that a change outside paths.write is refused at integration, or run in audit mode"
		case events.PolicyPermissionNetwork:
			return "Agent network needs the pinned Codex sandbox setting (F3.9b); run in audit mode until then"
		}
		return "an Agent node's shell and commands cannot be enforced in v0; remove the key or run in audit mode"
	}
	switch permission {
	case events.PolicyPermissionPathsWrite:
		return "Shell write confinement needs the Landlock helper (F3.9b) on a kernel with Landlock; run in audit mode until then"
	case events.PolicyPermissionNetwork:
		return "Shell network isolation needs user and network namespaces (F3.9b); run in audit mode until then"
	}
	return "this runner does not build the launcher check for shell and commands (tarmind enables it since F3.9a T6a); use a runner that does, or run in audit mode"
}

// WarnUnheldWrites records, in audit mode, that a node's paths.write cannot be
// held to its root (a pattern leaves it through a symbolic link, or the root
// cannot be resolved): the permission becomes unenforceable and unapplied and
// the node carries the warning (owner decision 2026-12-22 on PR #401: such a
// root blocks only in enforce mode). A node without that permission only gets
// the warning.
func (r *Report) WarnUnheldWrites(nodeID string, warning Warning) {
	for i := range r.Nodes {
		node := &r.Nodes[i]
		if node.ID != nodeID {
			continue
		}
		for j := range node.Permissions {
			if node.Permissions[j].Name == events.PolicyPermissionPathsWrite {
				node.Permissions[j].State, node.Permissions[j].Applied = events.PolicyStateUnenforceable, false
			}
		}
		node.Warnings = append(node.Warnings, warning)
	}
}
