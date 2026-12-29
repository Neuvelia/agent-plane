package graph

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// Execution policy surface (F3.9a T1, ADR-0029). A graph may declare a
// top-level policy block and a node may declare config.policy. This file holds
// the typed request and the pure functions over it; reading the authored
// mapping is in policy_read.go and validation in policy_validation.go.
//
// The run preflight evaluates a policy (F3.9a T4: internal/app/permissions
// and internal/runtime), the launcher checks it (T5), violations are recorded
// (T6) and an isolated Agent's writes are held at integration (T7). The types
// here are the contract they consume.

// PolicyConfig holds the authored top-level policy block as decoded: an open
// mapping like NodeConfig, interpreted only by ReadGraphPolicy and Validate so
// that a malformed value is reported as a diagnostic that never echoes it. Nil
// means the graph declares no policy.
type PolicyConfig map[string]any

// policyKey is the node config key and the top-level field of a policy.
const policyKey = "policy"

// PolicyMode says whether a policy only records (audit) or also blocks
// (enforce). The zero value is audit, the documented default (Open question 6).
type PolicyMode string

// The two modes; the event contract uses the same words (events.PolicyMode*).
const (
	PolicyModeAudit   PolicyMode = "audit"
	PolicyModeEnforce PolicyMode = "enforce"
)

// EffectiveMode returns the stronger of the mode the runner chose and the mode
// the graph declares (requirement 4): a graph can raise the runner's mode but
// never lower it. An empty mode counts as audit.
func EffectiveMode(runner, declared PolicyMode) PolicyMode {
	if runner == PolicyModeEnforce || declared == PolicyModeEnforce {
		return PolicyModeEnforce
	}
	return PolicyModeAudit
}

// Toggle is an on/off permission. The zero value means not declared, which
// requests no restriction (requirement 2).
type Toggle string

// The two declared toggle values.
const (
	ToggleOn  Toggle = "on"
	ToggleOff Toggle = "off"
)

// narrows reports whether t is no wider than limit: off is narrower than on,
// and anything is allowed under an undeclared limit.
func (t Toggle) narrows(limit Toggle) bool {
	return limit != ToggleOff || t == ToggleOff
}

// PathSet is a declared paths.write request. Rules are normalized by the F1.8
// matcher (internal/domain/scope); a declared empty set means no writes.
type PathSet struct {
	Declared bool
	Rules    scope.Rules
}

// narrows reports whether every rule of p is inside limit (subset by pattern).
func (p PathSet) narrows(limit PathSet) bool {
	if !limit.Declared {
		return true
	}
	if !p.Declared {
		return false
	}
	for _, rule := range p.Rules {
		if !limit.Rules.Allows(rule) {
			return false
		}
	}
	return true
}

// CommandSet is a declared commands allowlist of names or absolute paths,
// compared exactly; a declared empty set allows no command.
type CommandSet struct {
	Declared bool
	Names    []string
}

// narrows reports whether every name of c is in limit.
func (c CommandSet) narrows(limit CommandSet) bool {
	if !limit.Declared {
		return true
	}
	if !c.Declared {
		return false
	}
	allowed := make(map[string]bool, len(limit.Names))
	for _, name := range limit.Names {
		allowed[name] = true
	}
	for _, name := range c.Names {
		if !allowed[name] {
			return false
		}
	}
	return true
}

// Permissions is one set of requested restrictions: a graph's defaults or a
// node's own config.policy. An undeclared member restricts nothing.
type Permissions struct {
	WritePaths PathSet
	Network    Toggle
	Shell      Toggle
	Commands   CommandSet
}

// Policy is the top-level policy block. HumanGateAt is the F3.9d threshold
// (policy.human_gate_at, L2 or L3); the zero value means none is declared.
type Policy struct {
	Mode        PolicyMode
	Defaults    Permissions
	HumanGateAt blastradius.Level
}

// EffectivePermissions merges a node's own request over the graph defaults
// (requirement 6): a key the node declares replaces the default, any other key
// keeps it. It does no I/O and assumes Validate accepted the narrowing.
func EffectivePermissions(defaults, node Permissions) Permissions {
	out := defaults
	if node.WritePaths.Declared {
		out.WritePaths = node.WritePaths
	}
	if node.Network != "" {
		out.Network = node.Network
	}
	if node.Shell != "" {
		out.Shell = node.Shell
	}
	if node.Commands.Declared {
		out.Commands = node.Commands
	}
	return out
}

// widenedKeys lists, in key order, the policy keys whose node value is wider
// than the graph default (requirement 3). A key the node leaves undeclared
// inherits the default and widens nothing.
func widenedKeys(defaults, node Permissions) []string {
	var keys []string
	if node.WritePaths.Declared && !node.WritePaths.narrows(defaults.WritePaths) {
		keys = append(keys, "paths.write")
	}
	if node.Network != "" && !node.Network.narrows(defaults.Network) {
		keys = append(keys, "network")
	}
	if node.Shell != "" && !node.Shell.narrows(defaults.Shell) {
		keys = append(keys, "shell")
	}
	if node.Commands.Declared && !node.Commands.narrows(defaults.Commands) {
		keys = append(keys, "commands")
	}
	return keys
}

// ErrPolicyInvalid marks a policy value that ReadGraphPolicy or ReadNodePolicy
// refused. The message names the key, never the offending value.
var ErrPolicyInvalid = errors.New("invalid policy")

// ReadGraphPolicy reads a top-level policy block. A nil block is the audit
// default with no restriction.
func ReadGraphPolicy(config PolicyConfig) (Policy, error) {
	reader := &policyReader{}
	policy := reader.graphPolicy(config)
	return policy, reader.err()
}

// ReadNodePolicy reads one node's config.policy value as authored. Shell and
// Agent executors call it so their config checks accept exactly what Validate
// accepts; the graph package stays the owner of the grammar.
func ReadNodePolicy(value any) (Permissions, error) {
	reader := &policyReader{}
	permissions := reader.nodePermissions(value)
	return permissions, reader.err()
}

// NodePolicy returns the effective permissions of nodeID in a definition that
// Validate accepted: its config.policy merged over the graph defaults.
func NodePolicy(definition *Definition, nodeID string) (Permissions, error) {
	graphPolicy, err := ReadGraphPolicy(definition.Policy)
	if err != nil {
		return Permissions{}, err
	}
	node := Permissions{}
	if raw, present := definition.Nodes[nodeID].Config[policyKey]; present {
		if node, err = ReadNodePolicy(raw); err != nil {
			return Permissions{}, err
		}
	}
	return EffectivePermissions(graphPolicy.Defaults, node), nil
}
