package agentctl

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// order adds the dependency of depends_on: nothing when the script already
// reads the node, else an edge from every node of name (ADR-0069, alternative
// A). A human node is ordered by its decision, which it publishes only when
// approved.
func (b *builder) order(w *nodeWiring, name string) {
	id, ok := b.ids[name]
	if !ok {
		b.report.refuse(w.source.at("depends_on"), "depends_on names a node the source does not define", "")
		return
	}
	if b.edgesFull {
		return // already refused
	}
	if w.uses[name] {
		b.report.translate(w.source.at("depends_on"), "depends_on "+id, "the stdout edge from "+id)
		return
	}
	b.deps[w.source.name] = append(b.deps[w.source.name], name)
	output, valueType := "exit_code", graph.ValueTypeNumber
	if b.byName[name].kind == kindHuman {
		output, valueType = decisionPort, graph.ValueTypeString
	}
	for _, from := range b.nodes[name] {
		b.connect(w, edgeSpec{from: from, output: output, input: orderingPrefix + from.id, valueType: valueType})
		b.report.translate(w.source.at("depends_on"), "depends_on "+id, "edge "+from.id+".outputs."+output+" to input "+orderingPrefix+from.id)
	}
}

type edgeSpec struct {
	from          instance
	output, input string
	valueType     graph.ValueType
}

func (b *builder) connect(w *nodeWiring, e edgeSpec) {
	if b.expands && len(b.def.Edges) == maxEdges {
		b.edgesFull = true
		b.report.refuse("nodes", "foreach expands to more than "+strconv.Itoa(maxEdges)+" edges", "no feature")
	}
	if b.edgesFull {
		return
	}
	source := e.from.node
	if source.Outputs == nil {
		source.Outputs = map[string]graph.PortDefinition{}
	}
	if _, declared := source.Outputs[e.output]; !declared {
		source.Outputs[e.output] = graph.PortDefinition{Type: e.valueType}
	}
	addInput(w.at.node, e.input, e.valueType)
	b.def.Edges = append(b.def.Edges, graph.EdgeDefinition{
		From: graph.NodeOutputReference(e.from.id + ".outputs." + e.output),
		To:   graph.NodeInputReference(w.at.id + ".inputs." + e.input),
	})
}

func addInput(node *graph.NodeDefinition, id string, valueType graph.ValueType) {
	if node.Inputs == nil {
		node.Inputs = map[string]graph.PortDefinition{}
	}
	node.Inputs[id] = graph.PortDefinition{Type: valueType, Required: true}
}

// checkCycles reports a cycle for every back edge of a depth-first walk in
// source name order, up to maxCycles.
func (b *builder) checkCycles() {
	const open, done = 1, 2
	state := map[string]int{}
	var path []string
	var visit func(name string)
	visit = func(name string) {
		state[name] = open
		path = append(path, name)
		for _, next := range b.deps[name] {
			switch state[next] {
			case open:
				b.cycle(append(path[slices.Index(path, next):], next))
			case 0:
				visit(next)
			}
		}
		path = path[:len(path)-1]
		state[name] = done
	}
	for _, n := range b.source.nodes {
		if state[n.name] == 0 {
			visit(n.name)
		}
	}
}

func (b *builder) cycle(names []string) {
	b.cycles++
	if b.cycles > maxCycles {
		b.report.refuse("nodes", "there are more cycles than the ones listed", "")
		return
	}
	ids := make([]string, 0, maxCycleIDs)
	for _, name := range names[:min(len(names), maxCycleIDs)] {
		ids = append(ids, b.ids[name])
	}
	reason := "dependency cycle: " + strings.Join(ids, " depends on ")
	if more := len(names) - len(ids); more > 0 {
		reason += " and " + strconv.Itoa(more) + " more"
	}
	b.report.refuse("nodes", reason, "")
}
