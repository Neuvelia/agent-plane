package runtime

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Diagnostics about values and outputs carry long names shortened.
//
// roadmap: F0.2-AC6
func TestRunDiagnosticsShortenLongNames(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	text := graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	diagnostics := validateNodeOutputs(long, "work",
		map[string]graph.PortDefinition{long: text, "m" + long: text},
		map[string]graph.Value{"m" + long: graph.NewBooleanValue(true), "u" + long: graph.NewStringValue("")})
	diagnostics = append(diagnostics, unrecordedOutputs(&graph.Definition{ID: long, Outputs: map[string]graph.OutputDefinition{long: {From: "a.outputs.b"}}}, []string{"a.outputs.b"}).Diagnostics...)
	input := materialFault("token", "inputs."+long)
	diagnostics = append(diagnostics, graph.Diagnostic{Message: input.message, Location: graph.DiagnosticLocation{Path: input.path}})

	if len(diagnostics) != 5 {
		t.Fatalf("diagnostics = %.500v", diagnostics)
	}
	for _, d := range diagnostics {
		for _, carried := range []string{d.Message, d.GraphID, d.Location.Path} {
			if strings.Contains(carried, strings.Repeat("n", graph.MaxNodeIDLength+1)) {
				t.Errorf("%s carries a long name whole: %.300q", d.Code, carried)
			}
		}
	}
}

// roadmap: F0.2-AC6
func TestMissingKeptOutputShortensALongPortName(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	port := graph.PortDefinition{Type: graph.ValueTypeString}
	resumed := resumedRun{definition: &graph.Definition{
		ID: "g", Inputs: map[string]graph.InputDefinition{}, Edges: []graph.EdgeDefinition{},
		Nodes:   map[string]graph.NodeDefinition{"a": {Type: "shell", Outputs: map[string]graph.PortDefinition{long: port}}},
		Outputs: map[string]graph.OutputDefinition{"out": {From: graph.NodeOutputReference("a.outputs." + long)}},
	}}
	resumed.Plan.Kept = []string{"a"}
	err := resumed.checkOutputValues()
	if err == nil || !strings.Contains(err.Error(), "kept node") || strings.Contains(err.Error(), strings.Repeat("n", graph.MaxNodeIDLength+1)) {
		t.Fatalf("%.600v", err)
	}
}
