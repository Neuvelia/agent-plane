package graph

import (
	"fmt"

	"agentplane/internal/domain/blastradius"
)

// The policy.human_gate_at threshold (F3.9d FR5, ADR-0078 decision 4): a
// static check only. Each node whose static level is at or above the threshold
// must have a Human node among its transitive dependents, and none of its
// outputs may reach a graph output except through a Human node. Nothing is
// evaluated or blocked at run time (F5.9), and a v0 Human gate approves the
// producer's result, not its own side effects.

// humanGateMissingCode reports a node at or above the threshold that is not
// behind a Human node.
const humanGateMissingCode = "E_POLICY_HUMAN_GATE_MISSING"

// validateHumanGateThreshold runs after validateEdges, which records the
// dependencies it walks; ValidateDataflow runs it too because a connection can
// change its verdict. An unreadable policy is reported by validatePolicy, so
// the check is skipped here.
func (v *definitionValidator) validateHumanGateThreshold() {
	policy, err := ReadGraphPolicy(v.definition.Policy)
	if err != nil || policy.HumanGateAt == 0 {
		return
	}
	walk := v.newHumanGateWalk()
	for _, nodeID := range v.sortedNodes() {
		level := staticLevel(v.definition.Nodes[nodeID])
		if level < policy.HumanGateAt {
			continue
		}
		v.reportUngated(nodeID, level, walk.from(nodeID))
	}
}

// reportUngated reports a node whose walk reached a graph output, or else no
// Human node. Messages name the node, its level, the key and the output id;
// never a config value.
func (v *definitionValidator) reportUngated(nodeID string, level blastradius.Level, reach humanGateReach) {
	subject := fmt.Sprintf("node %s is at %s, at or above policy.human_gate_at,", quotedKey(nodeID), level)
	loc := DiagnosticLocation{NodeID: nodeID, Path: mapPath("nodes", nodeID)}
	switch {
	case reach.output != "":
		v.error(humanGateMissingCode, fmt.Sprintf("%s and reaches graph output %s without passing a human node", subject, quotedKey(reach.output)), loc,
			"route the value through a human node before it becomes a graph output, or raise policy.human_gate_at")
	case !reach.human:
		v.error(humanGateMissingCode, fmt.Sprintf("%s and has no human node downstream", subject), loc,
			"add a human node that depends on this node's result, or raise policy.human_gate_at")
	}
}

// humanGateWalk holds the forward dependencies and the graph outputs each node
// exposes.
type humanGateWalk struct {
	nodes      map[string]NodeDefinition
	dependents map[string][]string
	outputs    map[string]string
}

// humanGateReach is what a walk from one node found: human is true when a
// Human node depends on it, output is the first graph output (by id) it
// reaches without passing a Human node.
type humanGateReach struct {
	human  bool
	output string
}

func (v *definitionValidator) newHumanGateWalk() humanGateWalk {
	walk := humanGateWalk{nodes: v.definition.Nodes, dependents: map[string][]string{}, outputs: map[string]string{}}
	for _, dep := range v.dependencies {
		walk.dependents[dep.from] = append(walk.dependents[dep.from], dep.to)
	}
	for _, outputID := range sortedOutputIDs(v.definition.Outputs) {
		from, ok := parseNodeOutputReference(string(v.definition.Outputs[outputID].From))
		if _, seen := walk.outputs[from.nodeID]; ok && !seen {
			walk.outputs[from.nodeID] = outputID
		}
	}
	return walk
}

// from walks the dependents of start without passing a Human node. Each node
// is visited once, so a cycle (reported by validateCycles) ends the walk.
func (w humanGateWalk) from(start string) humanGateReach {
	var reach humanGateReach
	seen := map[string]bool{start: true}
	pending := []string{start}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if output, exposed := w.outputs[id]; exposed && (reach.output == "" || output < reach.output) {
			reach.output = output
		}
		for _, next := range w.dependents[id] {
			if w.nodes[next].Type == nodeTypeHuman {
				reach.human = true
			} else if !seen[next] {
				seen[next] = true
				pending = append(pending, next)
			}
		}
	}
	return reach
}

// staticLevel maps a node's type and config to the facts of
// blastradius.StaticLevel. A type outside the closed set is no kind, which
// fails closed to L3.
func staticLevel(node NodeDefinition) blastradius.Level {
	facts := blastradius.StaticNode{}
	switch node.Type {
	case "agent":
		facts.Kind = blastradius.KindAgent
		facts.EnvironmentRefs = declaredNonEmpty(node.Config["environment_refs"])
	case "shell":
		facts.Kind = blastradius.KindShell
		facts.SecretEnv = declaredNonEmpty(node.Config[secretEnvKey])
	case nodeTypeGate:
		facts.Kind = blastradius.KindReadOnlyGate
		if node.Config["kind"] == gateKindTestCommand {
			facts.Kind = blastradius.KindCommandGate
		}
	case nodeTypeHuman:
		facts.Kind = blastradius.KindHuman
	}
	return blastradius.StaticLevel(facts)
}

// declaredNonEmpty reports whether a config value is present and not an empty
// list or mapping. A malformed value counts as declared, so it fails closed;
// the executor reports it.
func declaredNonEmpty(raw any) bool {
	switch value := raw.(type) {
	case nil:
		return false
	case []any:
		return len(value) > 0
	case []string:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	case map[string]string:
		return len(value) > 0
	}
	return true
}
