package resume

import (
	"slices"

	"agentplane/internal/domain/graph"
)

// checkValues refuses a resume whose remaining nodes or graph outputs need a
// recorded value that cannot be read back.
func checkValues(plan Plan, h *history, bindings *graph.BindingPlan, facts Facts) error {
	sources, err := bindings.ReadSources(consumers(plan))
	if err != nil {
		return err
	}
	var missing, corrupt []AffectedValue
	for _, value := range recordedValues(sources, plan.Kept, h, facts.GraphInputs) {
		switch facts.ValueFiles[value.SHA256] {
		case ValueFileVerified:
		case ValueFileCorrupt:
			corrupt = append(corrupt, value)
		default:
			missing = append(missing, value)
		}
	}
	if len(missing) > 0 {
		return refuseValues(CodeValuesMissing, "recorded values are missing", missing)
	}
	if len(corrupt) > 0 {
		return refuseValues(CodeValueCorrupt, "value files do not match their recorded hash", corrupt)
	}
	return nil
}

// recordedValues returns the sources that must exist now, with their recorded
// hashes, in the order of sources. A value of a node that is not kept is
// produced later or never, and an optional graph input may not have been
// supplied; neither is looked for.
func recordedValues(sources []graph.ValueSource, kept []string, h *history, graphInputs map[string]string) []AffectedValue {
	var values []AffectedValue
	for _, source := range sources {
		hashes := graphInputs
		if source.NodeID != "" {
			if !slices.Contains(kept, source.NodeID) {
				continue
			}
			hashes = h.nodes[source.NodeID].valueRef
		}
		if hash, recorded := hashes[source.Port]; recorded || source.Required {
			values = append(values, AffectedValue{NodeID: source.NodeID, Port: source.Port, SHA256: hash})
		}
	}
	return values
}

// consumers lists the nodes the resume may run. Uncertain nodes count unless the
// resume only finishes the run, so one refusal names every value that a later
// --retry would need too.
func consumers(plan Plan) []string {
	nodes := slices.Concat(plan.Pending, plan.Waiting)
	if plan.Finish == "" {
		nodes = append(nodes, plan.Uncertain...)
	}
	return nodes
}
