package permissions

import (
	"fmt"
	"slices"
	"sort"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// ReportVersion is the version of the Report JSON contract.
const ReportVersion = 1

// How a node's graph treats one permission. A declared value that restricts
// nothing (network: on) is shown apart from an absent key (requirement 2).
const (
	RequestRestricted              = "requested"
	RequestUnrestrictedDeclared    = "unrestricted (declared)"
	RequestUnrestrictedNotDeclared = "unrestricted (not declared)"
)

// Permission is one permission of one node. State is what this machine can do;
// Applied is true only when the effective mode enforces it.
type Permission struct {
	Name    string   `json:"name"`
	Request string   `json:"request"`
	Value   []string `json:"value"`
	State   string   `json:"state"`
	Applied bool     `json:"applied"`
}

// NodeReport lists the permissions of a node and the names, never the values,
// of the secrets assigned to it. Gate and Human nodes have no permissions.
type NodeReport struct {
	ID          string       `json:"id"`
	Type        string       `json:"type"`
	Permissions []Permission `json:"permissions"`
	Secrets     []string     `json:"secrets"`
	// Warnings are preflight findings that block nothing by themselves; absent
	// when there is none, so a report without one is unchanged.
	Warnings []Warning `json:"warnings,omitempty"`
	// Check is what the node's test_command Gate is held to; absent for a node
	// whose check nothing asks to confine (F3.9f requirement 12).
	Check *Check `json:"check,omitempty"`
	// secretsUnobserved is true for a node holding a secret whose workspace this
	// machine cannot scan for it (F3.8 requirement 13). Admit reads it and the
	// report shows it as a warning; the field is not part of the report contract.
	secretsUnobserved bool
}

// Warning is one preflight finding of a node: an audit-mode finding about its
// paths.write, or in any mode a secret that nothing can be searched for. Its
// message names the node and never quotes a path or a value.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Report is the consent surface of a graph: every node, every requested
// permission, every secret assignment, and what this machine can do about them.
type Report struct {
	Version int          `json:"version"`
	Mode    string       `json:"mode"`
	Nodes   []NodeReport `json:"nodes"`
}

// Build computes the report of a definition that Validate accepted, in the
// mode the graph declares. It lists every node in ID order and holds no secret
// value.
func Build(definition *graph.Definition, machine Machine) (Report, error) {
	return BuildForRunner(definition, graph.PolicyModeAudit, machine)
}

// BuildForRunner is Build in the effective mode of a run: the stronger of the
// mode the runner chose and the mode the graph declares (requirement 4).
func BuildForRunner(definition *graph.Definition, runner graph.PolicyMode, machine Machine) (Report, error) {
	policy, err := graph.ReadGraphPolicy(definition.Policy)
	if err != nil {
		return Report{}, fmt.Errorf("read graph policy: %w", err)
	}
	mode := string(graph.EffectiveMode(runner, policy.Mode))
	grants := graph.PlanSecrets(definition).Grants
	ids := make([]string, 0, len(definition.Nodes))
	for id := range definition.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	report := Report{Version: ReportVersion, Mode: mode, Nodes: make([]NodeReport, 0, len(ids))}
	for _, id := range ids {
		node, err := nodeReport(definition, id, mode, machine)
		if err != nil {
			return Report{}, err
		}
		node.Secrets = secretNames(grants[id])
		node.secretsUnobserved = len(node.Secrets) > 0 && !machine.observes(id) && !slices.Contains(machine.Idle, id)
		if node.secretsUnobserved {
			node.Warnings = append(node.Warnings, unsearchedWarning(node, mode))
		}
		report.Nodes = append(report.Nodes, node)
	}
	return report, nil
}

func nodeReport(definition *graph.Definition, id, mode string, machine Machine) (NodeReport, error) {
	node := definition.Nodes[id]
	report := NodeReport{ID: id, Type: node.Type, Permissions: []Permission{}}
	if node.Type != "shell" && node.Type != "agent" {
		return report, nil
	}
	effective, err := graph.NodePolicy(definition, id)
	if err != nil {
		return NodeReport{}, fmt.Errorf("read policy of node %q: %w", id, err)
	}
	subj := subject{
		nodeType: node.Type, mode: mode, worktree: node.Config["isolation"] == "worktree", workTree: machine.WorkTrees[id],
		facts: machine.Facts, mechanism: machine.Mechanisms,
		confinable: confinableWrites(node, effective.WritePaths) && covered(node, machine.Mechanisms),
		offline:    effective.Network == graph.ToggleOff && covered(node, machine.Mechanisms),
	}
	for _, request := range requests(effective) {
		state := subj.state(request.name)
		report.Permissions = append(report.Permissions, Permission{
			Name: request.name, Request: request.kind, Value: request.value, State: state,
			Applied: mode == events.PolicyModeEnforce && request.kind == RequestRestricted && applicable(state),
		})
	}
	return report, nil
}

type request struct {
	name  string
	kind  string
	value []string
}

// requests lists the four permissions in a fixed order.
func requests(p graph.Permissions) []request {
	paths := request{name: events.PolicyPermissionPathsWrite, kind: RequestUnrestrictedNotDeclared, value: []string{}}
	if p.WritePaths.Declared {
		paths.kind, paths.value = RequestRestricted, append([]string{}, p.WritePaths.Rules...)
	}
	commands := request{name: events.PolicyPermissionCommands, kind: RequestUnrestrictedNotDeclared, value: []string{}}
	if p.Commands.Declared {
		commands.kind, commands.value = RequestRestricted, append([]string{}, p.Commands.Names...)
	}
	return []request{paths, toggleRequest(events.PolicyPermissionNetwork, p.Network), toggleRequest(events.PolicyPermissionShell, p.Shell), commands}
}

func toggleRequest(name string, toggle graph.Toggle) request {
	switch toggle {
	case graph.ToggleOff:
		return request{name: name, kind: RequestRestricted, value: []string{string(toggle)}}
	case graph.ToggleOn:
		return request{name: name, kind: RequestUnrestrictedDeclared, value: []string{string(toggle)}}
	}
	return request{name: name, kind: RequestUnrestrictedNotDeclared, value: []string{}}
}

func secretNames(grants []graph.SecretGrant) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, grant := range grants {
		if !seen[grant.Secret] {
			seen[grant.Secret] = true
			names = append(names, grant.Secret)
		}
	}
	sort.Strings(names)
	return names
}
