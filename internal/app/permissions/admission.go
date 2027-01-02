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

// CodeSecretSearchUnobserved is the code of the report warning about a node
// that holds a secret where nothing can be searched for it (ADR-0029, "secrets
// on Windows", S5).
const CodeSecretSearchUnobserved = "secret_search_unobserved"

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
// policy_unenforceable, and so is a secret whose node works where nothing can
// show that the secret stayed out of the files (#455 decision 1); a node
// holding a secret must declare network; and a node with any of these faults
// has none of its grants admitted (secret_policy_denied, one per secret). Nodes
// are visited in report order, which is ID order.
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
				Code: CodeSecretPolicyDenied, Node: node.ID, Path: secretEnvPath(node.ID),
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
			Message:    fmt.Sprintf("node %q: permission %s cannot be enforced on this machine", node.ID, permission.Name),
			Suggestion: remedy(node.Type, permission.Name),
		})
	}
	if node.secretsUnobserved {
		faults = append(faults, Fault{
			Code: CodeUnenforceable, Node: node.ID, Path: secretEnvPath(node.ID),
			Message:    fmt.Sprintf("node %q holds a secret and its workspace cannot be checked for it", node.ID),
			Suggestion: searchableSetup(node.Type) + "; or use audit mode, which records the gap and does not block. A Git that does not answer in time gives the same finding",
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

// searchableSetup says where a node's changed files can be searched for its
// secret.
func searchableSetup(nodeType string) string {
	return "on Linux or macOS, run the node with its " + directoryKey(nodeType) + " at the root of a Git work tree that has a commit, no submodules and no unresolved merge; a loop step in a clean repository without submodules can use isolation: worktree instead"
}

// unsearchedWarning says, before the run, that the files a node changes cannot
// be searched for the secret it holds, and what the mode does about it.
func unsearchedWarning(node NodeReport, mode string) Warning {
	effect := "the run records that they were not searched"
	if mode == events.PolicyModeEnforce {
		effect = "enforce mode does not start such a run"
	}
	return Warning{Code: CodeSecretSearchUnobserved, Message: fmt.Sprintf(
		"node %q holds a secret and the files it changes cannot be searched for it, so %s. To have them searched: %s. A Git that does not answer in time gives the same warning", node.ID, effect, searchableSetup(node.Type))}
}

// directoryKey is the config key of the directory a node works in.
func directoryKey(nodeType string) string {
	if nodeType == nodeTypeAgent {
		return "workspace"
	}
	return "cwd"
}

func secretEnvPath(nodeID string) string { return "nodes." + nodeID + ".config.secret_env" }

// policyKeyPath is the graph path of a permission's key.
func policyKeyPath(nodeID, permission string) string {
	key := permission
	if permission == events.PolicyPermissionPathsWrite {
		key = "paths.write"
	}
	return "nodes." + nodeID + ".config.policy." + key
}

// remedy says what would make a permission enforceable, following the platform
// matrix and "F3.9a consequences" of the spec. It is shown to users, so it
// names no feature or decision ID. It never claims a mechanism is present;
// audit mode is always the fallback, because it records without blocking.
func remedy(nodeType, permission string) string {
	const audit = "use audit mode, which records the request and does not block"
	if nodeType == nodeTypeAgent {
		switch permission {
		case events.PolicyPermissionPathsWrite:
			return "set isolation: worktree on this node (a loop Agent listed in units), so that a change outside paths.write is refused at integration, or " + audit
		case events.PolicyPermissionNetwork:
			return "this version cannot limit the network of an Agent step; " + audit
		}
		return "this version cannot limit which programs an Agent step runs; remove the key, or " + audit
	}
	switch permission {
	case events.PolicyPermissionPathsWrite:
		return "limiting where a Shell step writes needs Linux with Landlock (kernel 6.2 or newer), patterns that name folders (ending in / or /**, and ./ for the whole cwd) and no isolation: worktree; otherwise " + audit
	case events.PolicyPermissionNetwork:
		return "taking the network from a Shell step needs Linux that lets an ordinary user create user and network namespaces; otherwise " + audit
	}
	return "this runner cannot check which programs a step starts; use a runner that can, or " + audit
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
