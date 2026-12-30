// Package agentctl translates agentctl YAML v1 graphs into schema v0 graph
// definitions (F0.1a, ADR-0069). It only reads and writes text: nothing in a
// source is executed or resolved.
package agentctl

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Format is the --from value and metadata.import.format.
const Format = "agentctl-v1"

var (
	stdoutRef = regexp.MustCompile(`^nodes\.([^{}\s]+)\.output\.stdout$`)
	inputRef  = regexp.MustCompile(`^inputs\.([A-Za-z0-9_.-]+)$`)
	stateRef  = regexp.MustCompile(`^nodes\.[^{}\s]+\.state$`)
)

const (
	orderingPrefix = "after_"
	decisionPort   = "decision"
	// The report names at most maxCycles cycles with maxCycleIDs ids each.
	maxCycles, maxCycleIDs = 20, 10
)

// Options are the settings of one import.
type Options struct {
	// Workdir resolves a relative cwd. It is empty or passes CheckWorkdir.
	Workdir string
}

// Import translates one source. The definition is nil when report.Unsupported
// is not empty. Report.Weakened lists the restrictions the definition drops:
// the caller decides whether that is allowed.
func Import(data []byte, options Options) (*graph.Definition, Report) {
	var report Report
	var definition *graph.Definition
	if root := readDocument(data, &report); root != nil {
		source := readSource(root, options.Workdir, &report)
		noteWorkdir(source, options.Workdir, &report)
		definition = translate(source, data, &report)
	}
	report.Sort()
	if len(report.Unsupported) > 0 {
		return nil, report
	}
	return definition, report
}

// noteWorkdir says that the graph now depends on this machine, or that the
// flag did nothing.
func noteWorkdir(source sourceGraph, workdir string, report *Report) {
	used := false
	for _, n := range source.nodes {
		if n.joined {
			used = true
			report.warn(n.at("cwd"), "the graph holds a path of this machine, taken from --workdir")
		}
	}
	if workdir != "" && !used {
		report.warn("", "--workdir was not used: no cwd was resolved against it")
	}
}

type builder struct {
	source sourceGraph
	def    *graph.Definition
	report *Report
	ids    map[string]string // source node name -> node id, without item suffix
	nodes  map[string][]instance
	byName map[string]*sourceNode
	radius map[string]any      // node id -> blast_radius
	deps   map[string][]string // source node name -> names it depends on
	cycles int                 // dependency cycles found
	inputs map[string]string   // graph input id -> source input name
	// expands marks a source with a foreach, which bounds the edges too;
	// edgesFull that the bound was reached.
	expands, edgesFull bool
}

func translate(source sourceGraph, data []byte, report *Report) *graph.Definition {
	sum := sha256.Sum256(data)
	b := &builder{
		source: source, report: report, ids: map[string]string{}, nodes: map[string][]instance{},
		byName: map[string]*sourceNode{}, radius: map[string]any{}, deps: map[string][]string{}, inputs: map[string]string{},
		def: &graph.Definition{
			SchemaVersion: graph.SchemaVersionV0,
			Inputs:        map[string]graph.InputDefinition{},
			Nodes:         map[string]graph.NodeDefinition{},
			Edges:         []graph.EdgeDefinition{},
			Outputs:       map[string]graph.OutputDefinition{},
		},
	}
	if !b.withinBounds() {
		return nil
	}
	b.graphID()
	b.nodeIDs()
	for _, n := range source.nodes {
		for _, at := range b.nodes[n.name] {
			b.node(n, at)
		}
	}
	b.checkCycles()
	for _, instances := range b.nodes {
		for _, at := range instances {
			b.def.Nodes[at.id] = *at.node
		}
	}
	b.sortWiring()
	b.metadata(hex.EncodeToString(sum[:]))
	report.warn("", emptyEnvironment)
	return b.def
}

func (b *builder) graphID() {
	if b.source.name == "" {
		return // already refused
	}
	id, ok := identifier(b.source.name, "g-")
	if !ok {
		b.report.refuse("name", "name has no ASCII letter or digit to build the graph id from", "")
		return
	}
	b.def.ID = id
	b.report.translate("name", "name", "id "+id)
}

// nodeIDs names every node first, so references resolve in any order. A node
// whose name gives no id is judged under its shown name.
func (b *builder) nodeIDs() {
	taken := map[string]claimed{}
	for _, n := range b.source.nodes {
		b.byName[n.name] = n
		id, ok := identifier(n.name, "n-")
		if !ok {
			b.report.refuse(n.shown, "the node name has no ASCII letter or digit", "")
			id = n.shown
		} else if len(id) > graph.MaxNodeIDLength {
			b.report.refuse(n.shown, "the node name gives a node id longer than "+strconv.Itoa(graph.MaxNodeIDLength)+" characters", "no feature")
			ok, id = false, n.shown
		}
		b.ids[n.name] = id
		b.nodes[n.name] = newNodes(n, b.expand(n, id, taken))
		if ok && id != n.name {
			b.report.translate(n.shown, "node name", "node id "+id)
		}
	}
}

// newNodes gives every instance its empty node definition.
func newNodes(n *sourceNode, instances []instance) []instance {
	for i := range instances {
		if n.kind == kindHuman {
			instances[i].node = humanNode(n)
		} else {
			instances[i].node = &graph.NodeDefinition{Type: kindShell, TimeoutSeconds: n.timeout}
		}
	}
	return instances
}

// nodeWiring collects what the placeholders and dependencies of one node need.
type nodeWiring struct {
	source   *sourceNode
	at       instance
	script   string // the source script with the item spliced in
	inputEnv map[string]any
	envNames map[string]string // environment name -> what it carries
	uses     map[string]bool   // source names whose stdout the script reads
}

func (b *builder) node(n *sourceNode, at instance) {
	w := &nodeWiring{source: n, at: at, inputEnv: map[string]any{}, envNames: map[string]string{}, uses: map[string]bool{}}
	if n.kind == kindHuman {
		b.report.warn(n.at("type"), humanStops)
		if n.radius != nil {
			b.radius[at.id] = n.radius
		}
	} else {
		w.script = b.spliceItems(w)
		b.shellConfig(w, b.rewrite(w))
	}
	for _, name := range n.dependsOn {
		b.order(w, name)
	}
}

func (b *builder) shellConfig(w *nodeWiring, script string) {
	n := w.source
	command, args := "/bin/sh", []any{"-c", script}
	if n.strict {
		command, args = "/bin/bash", []any{"-euo", "pipefail", "-c", script}
		b.report.translate(n.at("strict"), "strict: true", "/bin/bash -euo pipefail -c")
	}
	config := graph.NodeConfig{"command": command, "args": args}
	if n.cwd != "" {
		config["cwd"] = n.cwd
	}
	// The dependencies add no input_env entry, so the map is complete here.
	if len(w.inputEnv) > 0 {
		config["input_env"] = w.inputEnv
	}
	w.at.node.Config = config
}

// rewrite replaces every supported placeholder of the script by a variable.
func (b *builder) rewrite(w *nodeWiring) string {
	script := w.script
	var out strings.Builder
	copied := 0
	for _, p := range scanPlaceholders(script) {
		if p.body == itemBody && w.source.foreach {
			continue // spliceItems has judged it
		}
		variable := b.resolve(w, p)
		if variable == "" {
			continue
		}
		replacement := "${" + variable + "}"
		if p.quoting == unquoted {
			replacement = `"` + replacement + `"`
			b.report.warn(w.source.at("run"), oneWord)
		}
		out.WriteString(script[copied:p.start])
		out.WriteString(replacement)
		copied = p.end
		original := script[p.start:p.end]
		if !plainName(p.body) {
			original = "{{ ... }}"
		}
		b.report.translate(w.source.at("run"), original, replacement+" (the shell no longer parses the value as script text)")
	}
	if copied > 0 {
		b.report.warn(w.source.at("run"), evaluatedAgain)
	}
	out.WriteString(script[copied:])
	return out.String()
}

// resolve returns the environment variable for one placeholder, or "" after
// refusing it.
func (b *builder) resolve(w *nodeWiring, p placeholder) string {
	refuse := func(reason, feature string) string {
		b.refuseAt(w, w.script, p, reason, feature)
		return ""
	}
	stdout, input := stdoutRef.FindStringSubmatch(p.body), inputRef.FindStringSubmatch(p.body)
	switch {
	case p.body == itemBody:
		return refuse("{{ item }} needs a literal foreach on its node", "no feature")
	case stateRef.MatchString(p.body):
		return refuse("{{ nodes.X.state }} is not imported", "no feature")
	case stdout == nil && input == nil:
		return refuse("unsupported placeholder form; only {{ nodes.X.output.stdout }}, {{ inputs.k }} and {{ item }} are imported", "no feature")
	case p.quoting == untracked:
		return refuse(p.why+" cannot be rewritten safely; rewrite that line so the placeholder is unquoted or in double quotes", "no feature")
	case stdout != nil:
		return b.useStdout(w, p, stdout[1])
	}
	return b.useInput(w, input[1])
}

// refuseAt refuses one placeholder and names its line in the source script.
func (b *builder) refuseAt(w *nodeWiring, script string, p placeholder, reason, feature string) {
	line := 1 + w.source.skipped + strings.Count(script[:p.start], "\n")
	b.report.refuse(w.source.at("run"), reason+" (script line "+strconv.Itoa(line)+")", feature)
}

// stdoutSource returns the one node whose stdout name stands for, or false
// after refusing it.
func (b *builder) stdoutSource(w *nodeWiring, p placeholder, name string) (instance, bool) {
	_, ok := b.ids[name]
	switch {
	case !ok:
		b.report.refuse(w.source.at("run"), "a placeholder names a node the source does not define", "")
	case b.byName[name].kind == kindHuman:
		b.refuseAt(w, w.script, p, "a placeholder reads the stdout of a human node, which has none", "no feature")
	case b.byName[name].foreach:
		b.refuseAt(w, w.script, p, "a placeholder reads the stdout of a foreach node, which has one per item", "no feature")
	default:
		return b.nodes[name][0], true
	}
	return instance{}, false
}

func (b *builder) useStdout(w *nodeWiring, p placeholder, name string) string {
	from, ok := b.stdoutSource(w, p, name)
	if !ok {
		return ""
	}
	id := from.id
	port, variable := "from_"+id+"_stdout", "AP_FROM_"+envPart(id)+"_STDOUT"
	if !b.claim(w, variable, "stdout of "+id) {
		return ""
	}
	if !w.uses[name] {
		w.uses[name] = true
		b.connect(w, edgeSpec{from: from, output: "stdout", input: port, valueType: graph.ValueTypeString})
		b.deps[w.source.name] = append(b.deps[w.source.name], name)
		w.inputEnv[port] = variable
		b.report.warn(w.source.at("run"), trailingNewline(id))
		if !slices.Contains(w.source.dependsOn, name) {
			b.report.warn(w.source.at("run"), "the script reads "+id+" without depends_on; the edge adds the dependency")
		}
	}
	return variable
}

func (b *builder) useInput(w *nodeWiring, name string) string {
	id, ok := identifier(name, "in-")
	if !ok {
		b.report.refuse(w.source.at("run"), "an input name has no ASCII letter or digit", "")
		return ""
	}
	if other, seen := b.inputs[id]; seen && other != name {
		b.report.refuse(w.source.at("run"), "inputs "+shownName(other, "input", 1)+" and "+shownName(name, "input", 2)+" give the same graph input "+id, "")
		return ""
	}
	port, variable := "input_"+id, "AP_INPUT_"+envPart(id)
	if !b.claim(w, variable, "graph input "+id) {
		return ""
	}
	b.inputs[id] = name
	b.def.Inputs[id] = graph.InputDefinition{Type: graph.ValueTypeString, Required: true}
	if _, bound := w.inputEnv[port]; !bound {
		addInput(w.at.node, port, graph.ValueTypeString)
		w.inputEnv[port] = variable
		b.def.GraphInputBindings = append(b.def.GraphInputBindings, graph.GraphInputBindingDefinition{
			From: graph.GraphInputReference("inputs." + id),
			To:   graph.NodeInputReference(w.at.id + ".inputs." + port),
		})
	}
	return variable
}

// claim reserves an environment variable of one node for one value.
func (b *builder) claim(w *nodeWiring, variable, carries string) bool {
	other, taken := w.envNames[variable]
	if taken && other != carries {
		b.report.refuse(w.source.at("run"), other+" and "+carries+" give the same environment variable "+variable, "")
		return false
	}
	w.envNames[variable] = carries
	return true
}

func (b *builder) sortWiring() {
	slices.SortFunc(b.def.Edges, func(x, y graph.EdgeDefinition) int { return strings.Compare(string(x.To), string(y.To)) })
	slices.SortFunc(b.def.GraphInputBindings, func(x, y graph.GraphInputBindingDefinition) int {
		return strings.Compare(string(x.To), string(y.To))
	})
}

// metadata records the provenance, and nothing about the machine.
func (b *builder) metadata(sum string) {
	record := map[string]any{"format": Format, "source_sha256": sum, "name": b.source.name}
	b.report.Sort()
	if len(b.report.Weakened) > 0 {
		weakened := make([]any, 0, len(b.report.Weakened))
		for _, w := range b.report.Weakened {
			weakened = append(weakened, w.Location)
		}
		record["weakened"] = weakened
	}
	if len(b.radius) > 0 {
		record["blast_radius"] = b.radius
	}
	b.def.Metadata = graph.Metadata{"import": record}
}
