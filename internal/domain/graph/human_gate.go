package graph

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
)

// The policy.human_gate_at threshold (F3.9d FR5, ADR-0078 decision 4 and the
// owner decision of 2026-12-20, rule B): a static check only. Each node whose
// static level is at or above the threshold must have a Human node among its
// transitive dependents. A graph output whose source node is that producer or
// one of its transitive dependents is allowed only when the source waits for
// an approval that covers the producer: the source is, or transitively depends
// on, a Human node that transitively depends on the producer. A source fed by
// the producer without waiting for the Human node is refused even when the
// Human node exists, which covers on_reject: continue. Nothing is evaluated or
// blocked at run time (F5.9), and a v0 Human gate approves the producer's
// result, not its own side effects.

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
	graph := v.newHumanGateGraph()
	for _, nodeID := range v.sortedNodes() {
		level := staticLevel(v.definition.Nodes[nodeID])
		if level < policy.HumanGateAt {
			continue
		}
		v.reportUngated(nodeID, level, graph.verdict(nodeID))
	}
}

// reportUngated reports a node that feeds a graph output whose source does not
// wait for a covering Human node, or else has no Human node downstream.
// Messages name the node, its level, the key, the output and its source node;
// never a config value.
func (v *definitionValidator) reportUngated(nodeID string, level blastradius.Level, verdict humanGateVerdict) {
	subject := fmt.Sprintf("node %s is at %s, at or above policy.human_gate_at,", quotedKey(nodeID), level)
	loc := DiagnosticLocation{NodeID: nodeID, Path: mapPath("nodes", nodeID)}
	switch {
	case verdict.unwaited.outputID != "":
		v.error(humanGateMissingCode, fmt.Sprintf("%s and feeds graph output %s, whose source node %s does not wait for a human node that depends on it",
			subject, quotedKey(verdict.unwaited.outputID), quotedKey(verdict.unwaited.nodeID)), loc, unwaitedHint(nodeID, verdict.unwaited))
	case !verdict.human:
		v.error(humanGateMissingCode, fmt.Sprintf("%s and has no human node downstream", subject), loc,
			"add a human node that depends on this node's result, or raise policy.human_gate_at")
	}
}

// unwaitedHint names the change that satisfies rule B. A producer exposing its
// own result cannot wait for a Human node downstream of itself, so the output
// has to come from another node.
func unwaitedHint(nodeID string, source graphOutputSource) string {
	if source.nodeID == nodeID {
		return fmt.Sprintf("take graph output %s from a node that depends on the decision of a human node that depends on this node, or raise policy.human_gate_at",
			quotedKey(source.outputID))
	}
	return fmt.Sprintf("make node %s depend on the decision of a human node that depends on this node, or raise policy.human_gate_at",
		quotedKey(source.nodeID))
}

// humanGateGraph holds the forward edge dependencies (graph input bindings are
// not edges) and the source node of each graph output.
type humanGateGraph struct {
	nodes      map[string]NodeDefinition
	dependents map[string][]string
	sources    []graphOutputSource
}

// graphOutputSource is a graph output and the node its value comes from.
type graphOutputSource struct {
	outputID string
	nodeID   string
}

// humanGateVerdict is what the check found for one producer: human is true
// when a Human node depends on it; unwaited is the first graph output (by id)
// fed by it whose source does not wait for such a Human node.
type humanGateVerdict struct {
	human    bool
	unwaited graphOutputSource
}

func (v *definitionValidator) newHumanGateGraph() humanGateGraph {
	graph := humanGateGraph{nodes: v.definition.Nodes, dependents: map[string][]string{}}
	for _, dep := range v.dependencies {
		graph.dependents[dep.from] = append(graph.dependents[dep.from], dep.to)
	}
	for _, outputID := range sortedOutputIDs(v.definition.Outputs) {
		if from, ok := parseNodeOutputReference(string(v.definition.Outputs[outputID].From)); ok {
			graph.sources = append(graph.sources, graphOutputSource{outputID: outputID, nodeID: from.nodeID})
		}
	}
	return graph
}

// verdict applies AC5 and rule B to one producer.
func (g humanGateGraph) verdict(producer string) humanGateVerdict {
	fed := g.reachableFrom(producer)
	waiting := map[string]bool{}
	var verdict humanGateVerdict
	for id := range fed {
		if g.nodes[id].Type != nodeTypeHuman {
			continue
		}
		verdict.human = true
		waiting[id] = true
		for waiter := range g.reachableFrom(id) {
			waiting[waiter] = true
		}
	}
	for _, source := range g.sources {
		if (source.nodeID == producer || fed[source.nodeID]) && !waiting[source.nodeID] {
			verdict.unwaited = source
			break
		}
	}
	return verdict
}

// reachableFrom returns the transitive dependents of start through any node,
// Human nodes included. Each node is visited once, so a cycle (reported by
// validateCycles) ends the walk.
func (g humanGateGraph) reachableFrom(start string) map[string]bool {
	reached := map[string]bool{}
	pending := []string{start}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		for _, next := range g.dependents[id] {
			if !reached[next] {
				reached[next] = true
				pending = append(pending, next)
			}
		}
	}
	return reached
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
		facts.SecretEnv = declaredNonEmpty(node.Config[secretEnvKey])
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
