package agentctl

import (
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// radiusLevels are the blast_radius values of the architecture plan.
var radiusLevels = []string{"L1", "L2", "L3"}

const noRadiusUse = "blast_radius is only recorded in metadata.import.blast_radius: nothing uses it yet, and it neither adds nor removes an approval"

// readPrompt accepts what the human node validator accepts and the graph
// encoder can write unchanged.
func readPrompt(n *sourceNode, value *yaml.Node, report *Report) {
	text, ok := scalar(value, "!!str")
	trimmed := strings.TrimLeft(text, " \t\n")
	switch {
	case !ok || trimmed == "":
		report.refuse(n.at("prompt"), "prompt must be a nonempty string", "")
	case strings.ContainsFunc(trimmed, hiddenInPrompt):
		report.refuse(n.at("prompt"), "prompt must not contain control characters other than tab and newline", "")
	case len(trimmed) > graph.HumanPromptLimit:
		report.refuse(n.at("prompt"), "prompt is longer than "+strconv.Itoa(graph.HumanPromptLimit)+" bytes", "no feature")
	default:
		n.prompt = trimmed
		if trimmed != text {
			report.translate(n.at("prompt"), "leading blank space", "removed")
		}
		report.translate(n.at("prompt"), "prompt", "config.prompt")
	}
}

func hiddenInPrompt(r rune) bool { return r != '\n' && r != '\t' && isControl(r) }

func readBlastRadius(n *sourceNode, value *yaml.Node, report *Report) {
	if level, ok := integer(value); ok && value.Value == strconv.Itoa(level) && level >= 1 && level <= len(radiusLevels) {
		n.radius = level
	} else if name, ok := scalar(value, "!!str"); ok && slices.Contains(radiusLevels, name) {
		n.radius = name
	} else {
		report.refuse(n.at("blast_radius"), "blast_radius must be 1, 2, 3, L1, L2 or L3", "no feature")
		return
	}
	report.translate(n.at("blast_radius"), "blast_radius", "metadata.import.blast_radius")
	report.warn(n.at("blast_radius"), noRadiusUse)
}

const humanStops = "a rejection fails the run and skips every node that has not started, also one that does not wait for this approval; while the approval waits, such a node may not start"

// humanNode is the schema v0 form of a human node (ADR-0017). It keeps the
// default on_reject, so a rejection stops every node behind it.
func humanNode(n *sourceNode) *graph.NodeDefinition {
	config := graph.NodeConfig{}
	if n.prompt != "" {
		config["prompt"] = n.prompt
	}
	return &graph.NodeDefinition{
		Type: kindHuman, Config: config,
		Outputs: map[string]graph.PortDefinition{decisionPort: {Type: graph.ValueTypeString, Required: true}},
	}
}
