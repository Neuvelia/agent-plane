package main

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// tierAdapterCode is the diagnostic for a loop tier that names an adapter this
// build does not have (F1.6b). Whether a known adapter is registered and
// available is decided at run preflight, as for config.adapter.
const tierAdapterCode = "E_LOOP_TIERS_ADAPTER"

// tierAdapterDiagnostics reports, in the given node-id order, every loop tier
// whose adapter is not in the adapter table. Text outside the identifier
// grammar is left to graph.Validate and never echoed here.
func tierAdapterDiagnostics(def *graph.Definition, ids []string) []graph.Diagnostic {
	table := installedAdapters()
	var out []graph.Diagnostic
	for _, id := range ids {
		loop := def.Nodes[id].Loop
		if loop == nil || !locatable(id) {
			continue
		}
		for i, tier := range loop.Tiers {
			if _, known := table.row(agent.AdapterID(tier.Adapter)); known || !graph.ValidIdentifier(tier.Adapter) {
				continue
			}
			out = append(out, graph.Diagnostic{
				Severity:   graph.SeverityError,
				Code:       tierAdapterCode,
				Message:    fmt.Sprintf("node %q tier %d names unknown adapter %q", id, i+1, graph.ShownName(tier.Adapter)),
				GraphID:    shownGraphID(def.ID),
				Location:   graph.DiagnosticLocation{NodeID: id, Path: fmt.Sprintf("nodes.%s.loop.tiers[%d].adapter", id, i)},
				Suggestion: "use one of the adapters: " + table.ids(),
			})
		}
	}
	return out
}
