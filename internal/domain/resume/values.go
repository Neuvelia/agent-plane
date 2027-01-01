package resume

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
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

// applyUnrecordedOutputs finishes as failed a run that has a graph output
// reading a kept node without a recorded value: an accepted node does not run
// again, so no resume can produce it (F3.3-Q12, F3.3-Q13). Unfinished nodes do
// not change that. Any other finish comes first. An entry whose file is missing
// or corrupt is recorded and left to checkValues.
func (p *Plan) applyUnrecordedOutputs(h *history, bindings *graph.BindingPlan) error {
	if p.Finish.Ends() {
		return nil
	}
	sources, err := bindings.ReadSources(nil) // the graph outputs only
	if err != nil {
		return err
	}
	var unrecorded []AffectedValue
	for _, value := range recordedValues(sources, p.Kept, h, nil) {
		if value.SHA256 == "" {
			unrecorded = append(unrecorded, value)
		}
	}
	if len(unrecorded) > 0 {
		p.Finish = finishUnrecorded(unrecorded)
	}
	return nil
}

// unrecordedWarnings names, before anything runs, each graph output that makes
// the resume finish the run.
func unrecordedWarnings(finish Finish, outputs map[string]graph.OutputDefinition) []Warning {
	unrecorded := finish.UnrecordedOutputs()
	warnings := []Warning{}
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		from := string(outputs[name].From)
		if slices.ContainsFunc(unrecorded, func(v AffectedValue) bool { return v.String() == from }) {
			warnings = append(warnings, Warning{Code: WarnOutputUnrecorded, PIDs: []int{}, Text: fmt.Sprintf(
				"graph output %q reads %q, for which the run has no recorded value; that step does not run again, so no resume can produce it and the run is finished failed",
				graph.ShownName(name), graph.ShownName(from))})
		}
	}
	return warnings
}

// consumers lists the nodes the resume may run. Uncertain nodes count, so one
// refusal names every value that a later --retry would need too.
func consumers(plan Plan) []string {
	return slices.Concat(plan.Pending, plan.Waiting, plan.Uncertain)
}
