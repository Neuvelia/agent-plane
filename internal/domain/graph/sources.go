package graph

import (
	"fmt"
	"sort"
)

// ValueSource names one value a binding reads: an output port of NodeID, or
// the graph input Port when NodeID is empty.
type ValueSource struct {
	NodeID string
	Port   string
	// Required is false only for a graph input that may stay unset without a
	// diagnostic: neither the graph nor any bound node input requires it.
	Required bool
}

// ReadSources returns the distinct values read by the inputs of nodeIDs and by
// the graph outputs, sorted by node ID and port (graph inputs first). A missing
// Required source is what ResolveNodeInputs or ResolveGraphOutputs reports as a
// missing value.
func (p *BindingPlan) ReadSources(nodeIDs []string) ([]ValueSource, error) {
	if p == nil {
		return nil, fmt.Errorf("binding plan is nil")
	}
	var sources []ValueSource
	for _, output := range p.graphOutputs {
		sources = append(sources, ValueSource{NodeID: output.sourceNodeID, Port: output.sourcePortID, Required: true})
	}
	for _, nodeID := range nodeIDs {
		node, ok := p.nodes[nodeID]
		if !ok {
			return nil, fmt.Errorf("unknown node %q", nodeID)
		}
		for inputID, binding := range node.bindings {
			sources = append(sources, p.bindingSource(node.inputs[inputID], binding))
		}
	}
	return sortedSources(sources), nil
}

func (p *BindingPlan) bindingSource(input PortDefinition, binding resolvedBinding) ValueSource {
	if binding.graphInputID == "" {
		return ValueSource{NodeID: binding.sourceNodeID, Port: binding.sourcePortID, Required: true}
	}
	return ValueSource{Port: binding.graphInputID, Required: input.Required || p.graphInputs[binding.graphInputID].Required}
}

// sortedSources sorts and merges duplicates; a source is required when any of
// its bindings requires it.
func sortedSources(sources []ValueSource) []ValueSource {
	sort.Slice(sources, func(i, j int) bool {
		a, b := sources[i], sources[j]
		if a.NodeID != b.NodeID {
			return a.NodeID < b.NodeID
		}
		return a.Port < b.Port
	})
	merged := sources[:0]
	for _, source := range sources {
		last := len(merged) - 1
		if last >= 0 && merged[last].NodeID == source.NodeID && merged[last].Port == source.Port {
			merged[last].Required = merged[last].Required || source.Required
			continue
		}
		merged = append(merged, source)
	}
	return merged
}
