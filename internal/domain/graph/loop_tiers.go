package graph

import (
	"fmt"
	"maps"
)

// loopTiersBudgetCode reports tiers whose attempts do not add up to the loop's
// max_attempts (F1.6b requirement 3).
const loopTiersBudgetCode = "E_LOOP_TIERS_BUDGET"

// tierAdapterMaxBytes bounds a tier's adapter name, which every attempt of the
// tier records in the trace.
const tierAdapterMaxBytes = 64

// adapterConfigKey is the Agent config key that names the adapter.
const adapterConfigKey = "adapter"

// tierProducerType is the only node type whose loop may declare tiers.
const tierProducerType = nodeTypeAgent

// LoopTier is one step of an Agent loop's ladder (F1.6b, ADR-0066): the adapter
// that runs up to Attempts attempts before the loop moves to the next tier.
type LoopTier struct {
	Adapter  string
	Attempts int
	// Config is reserved for keys an adapter defines for its tiers. No adapter
	// defines any yet, so validation refuses a nonempty mapping.
	Config NodeConfig
}

// TierNodes returns the node as each tier's attempts run it, in tier order: an
// ordinary single-adapter node. A node without tiers is its own only entry, so
// callers check and detect every adapter of a node in one loop.
func (n NodeDefinition) TierNodes() []NodeDefinition {
	if n.Loop == nil || len(n.Loop.Tiers) == 0 {
		return []NodeDefinition{n}
	}
	nodes := make([]NodeDefinition, len(n.Loop.Tiers))
	for i := range n.Loop.Tiers {
		nodes[i] = n.tierNode(n.Loop.Tiers[i])
	}
	return nodes
}

func (n NodeDefinition) tierNode(tier LoopTier) NodeDefinition {
	config := make(NodeConfig, len(n.Config)+1)
	maps.Copy(config, n.Config)
	config[adapterConfigKey] = tier.Adapter
	loop := *n.Loop
	loop.Tiers = nil
	n.Config, n.Loop = config, &loop
	return n
}

// validateLoopTiers checks the ladder of one loop (F1.6b section A). Whether a
// named adapter exists is the composition root's check: the graph package knows
// no adapter.
func (v *definitionValidator) validateLoopTiers(id string, n NodeDefinition) {
	if n.Loop.Tiers == nil {
		return
	}
	path := mapPath("nodes", id) + ".loop.tiers"
	if len(n.Loop.Tiers) == 0 {
		v.loopTierError(id, path, "loop tiers must be a nonempty list", "list at least one tier or remove tiers")
		return
	}
	if n.Type != tierProducerType {
		v.loopTierError(id, path, "loop tiers require an Agent producer", "remove tiers from this loop")
	}
	if _, present := n.Config[adapterConfigKey]; present {
		v.loopTierError(id, path, "config.adapter and loop.tiers both name the adapter", "remove config.adapter; the tiers name every adapter of this node")
	}
	total, valid := 0, true
	for i, tier := range n.Loop.Tiers {
		valid = v.validateLoopTier(id, fmt.Sprintf("%s[%d]", path, i), tier) && valid
		total += tier.Attempts
	}
	if valid && total != n.Loop.Attempts() {
		v.error(loopTiersBudgetCode, fmt.Sprintf("tier attempts add up to %d but max_attempts is %d", total, n.Loop.Attempts()),
			DiagnosticLocation{NodeID: id, Path: path}, "make the attempts of all tiers add up to max_attempts (3 when omitted)")
	}
}

// validateLoopTier checks one tier and reports whether its attempts are in
// range, so the budget is compared only when every addend is meaningful.
func (v *definitionValidator) validateLoopTier(id, path string, tier LoopTier) bool {
	if !validIdentifier(tier.Adapter) || len(tier.Adapter) > tierAdapterMaxBytes {
		v.loopTierError(id, path+".adapter", "a loop tier must name an adapter", "set adapter to a registered adapter ID, for example codex")
	}
	if len(tier.Config) > 0 {
		v.loopTierError(id, path+".config", "no available adapter accepts tier configuration", "remove config from the tier; every tier uses the node's config")
	}
	if tier.Attempts < loopMinAttempts || tier.Attempts > loopMaxAttempts {
		v.loopTierError(id, path+".attempts", fmt.Sprintf("tier attempts must be from %d to %d", loopMinAttempts, loopMaxAttempts), "set attempts explicitly on every tier")
		return false
	}
	return true
}

func (v *definitionValidator) loopTierError(id, path, message, suggestion string) {
	v.error("E_LOOP_INVALID", message, DiagnosticLocation{NodeID: id, Path: path}, suggestion)
}
