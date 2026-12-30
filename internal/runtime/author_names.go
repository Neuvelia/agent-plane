package runtime

import (
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// shownRefusal shortens the graph ID in the diagnostics of a refused run, as
// graph validation does in its own.
func shownRefusal(err error) error {
	var refusal *run.PreflightError
	if errors.As(err, &refusal) {
		for i := range refusal.Diagnostics.Diagnostics {
			d := &refusal.Diagnostics.Diagnostics[i]
			d.GraphID = graph.ShownName(d.GraphID)
		}
	}
	return err
}

// undeclaredOutput reports an output an executor returned that the node does not
// declare. A long name is left out of the path.
func undeclaredOutput(graphID, nodeID, name string) graph.Diagnostic {
	path := "nodes." + nodeID + ".outputs"
	if len(name) <= graph.MaxNodeIDLength {
		path += fmt.Sprintf("[%q]", name)
	}
	return graph.Diagnostic{Severity: graph.SeverityError, Code: "E_NODE_OUTPUT_UNDECLARED", GraphID: graphID, Location: graph.DiagnosticLocation{NodeID: nodeID, Path: path}, Message: fmt.Sprintf("node %q returned undeclared output %q", nodeID, graph.ShownName(name)), Suggestion: "declare the output or stop returning it"}
}
