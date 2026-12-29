package api

import (
	"sort"
	"strings"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// GraphSummary is the part of a graph a run view needs: nodes, data-dependency
// edges and, for the node detail (F2.7, ADR-0019 amendment of 2026-11-17), the
// declared ports and port-level bindings. It is derived server-side from the
// run's stored graph snapshot so no client parses YAML. It carries names and
// types only, never values, configuration, paths or secrets.
type GraphSummary struct {
	Nodes    []GraphNode    `json:"nodes"`
	Edges    []GraphEdge    `json:"edges"`
	Bindings []GraphBinding `json:"bindings"`
}

// GraphNode is one node of the summary. Inputs and Outputs are sorted by name.
type GraphNode struct {
	ID          string      `json:"id"`
	Type        string      `json:"type"`
	MaxAttempts int         `json:"max_attempts,omitempty"`
	Inputs      []GraphPort `json:"inputs"`
	Outputs     []GraphPort `json:"outputs"`
}

// GraphEdge is a node-level data dependency, deduplicated.
type GraphEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// GraphPort is a declared node input or output.
type GraphPort struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// GraphBinding says which source feeds a node input: a node output
// (Source.Node and Source.Port) or a graph input (Source.Input).
type GraphBinding struct {
	Source BindingSource `json:"source"`
	Target BindingTarget `json:"target"`
}

// BindingSource is exactly one of a node output or a graph input name.
type BindingSource struct {
	Node  string `json:"node,omitempty"`
	Port  string `json:"port,omitempty"`
	Input string `json:"input,omitempty"`
}

// BindingTarget is a node input.
type BindingTarget struct {
	Node  string `json:"node"`
	Input string `json:"input"`
}

// summarizeGraph never fails: a snapshot that does not parse yields empty
// collections, as the run itself could not have used it.
func summarizeGraph(source []byte) GraphSummary {
	summary := GraphSummary{Nodes: []GraphNode{}, Edges: []GraphEdge{}, Bindings: []GraphBinding{}}
	def, err := yamlgraph.Parse(source)
	if err != nil {
		return summary
	}
	summary.Nodes = summaryNodes(def)
	summary.Edges = summaryEdges(def)
	summary.Bindings = summaryBindings(def)
	return summary
}

func summaryNodes(def *graph.Definition) []GraphNode {
	ids := make([]string, 0, len(def.Nodes))
	for id := range def.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	nodes := make([]GraphNode, 0, len(ids))
	for _, id := range ids {
		n := def.Nodes[id]
		node := GraphNode{ID: id, Type: n.Type, Inputs: summaryPorts(n.Inputs), Outputs: summaryPorts(n.Outputs)}
		if n.Loop != nil {
			node.MaxAttempts = n.Loop.Attempts()
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func summaryPorts(ports map[string]graph.PortDefinition) []GraphPort {
	out := make([]GraphPort, 0, len(ports))
	for name, p := range ports {
		out = append(out, GraphPort{Name: name, Type: string(p.Type), Required: p.Required})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func summaryEdges(def *graph.Definition) []GraphEdge {
	edges := []GraphEdge{}
	seen := map[GraphEdge]bool{}
	for _, e := range def.Edges {
		from, _, _ := strings.Cut(string(e.From), ".")
		to, _, _ := strings.Cut(string(e.To), ".")
		edge := GraphEdge{From: from, To: to}
		if from != "" && to != "" && !seen[edge] {
			seen[edge] = true
			edges = append(edges, edge)
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})
	return edges
}

// portReference splits "NODE.<kind>.PORT"; ok is false for any other shape.
func portReference(reference, kind string) (node, port string, ok bool) {
	parts := strings.Split(reference, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] != kind || parts[2] == "" {
		return "", "", false
	}
	return parts[0], parts[2], true
}

func summaryBindings(def *graph.Definition) []GraphBinding {
	bindings := []GraphBinding{}
	for _, e := range def.Edges {
		fromNode, fromPort, fromOK := portReference(string(e.From), "outputs")
		toNode, toInput, toOK := portReference(string(e.To), "inputs")
		if fromOK && toOK {
			bindings = append(bindings, GraphBinding{Source: BindingSource{Node: fromNode, Port: fromPort}, Target: BindingTarget{Node: toNode, Input: toInput}})
		}
	}
	for _, b := range def.GraphInputBindings {
		name, nameOK := strings.CutPrefix(string(b.From), "inputs.")
		toNode, toInput, toOK := portReference(string(b.To), "inputs")
		if nameOK && name != "" && !strings.Contains(name, ".") && toOK {
			bindings = append(bindings, GraphBinding{Source: BindingSource{Input: name}, Target: BindingTarget{Node: toNode, Input: toInput}})
		}
	}
	sort.Slice(bindings, func(i, j int) bool { return bindingLess(bindings[i], bindings[j]) })
	return bindings
}

// bindingLess orders by target node, target input, then source (node, port, graph input).
func bindingLess(a, b GraphBinding) bool {
	keyA := [5]string{a.Target.Node, a.Target.Input, a.Source.Node, a.Source.Port, a.Source.Input}
	keyB := [5]string{b.Target.Node, b.Target.Input, b.Source.Node, b.Source.Port, b.Source.Input}
	for i := range keyA {
		if keyA[i] != keyB[i] {
			return keyA[i] < keyB[i]
		}
	}
	return false
}
