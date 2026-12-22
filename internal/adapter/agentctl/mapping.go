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

	"agentplane/internal/domain/graph"
)

// Format is the --from value and metadata.import.format.
const Format = "agentctl-v1"

var (
	stdoutRef = regexp.MustCompile(`^nodes\.([^{}\s]+)\.output\.stdout$`)
	inputRef  = regexp.MustCompile(`^inputs\.([A-Za-z0-9_.-]+)$`)
	stateRef  = regexp.MustCompile(`^nodes\.[^{}\s]+\.state$`)
)

const (
	emptyEnvironment = "a shell node starts with an empty environment; a script that needs PATH, HOME or another variable must add it to env_allowlist"
	evaluatedAgain   = "a command that evaluates its argument again (eval, sh -c, ssh, let, (( )), [[ x -eq y ]], an array subscript) can still execute the value; review this script"
	// The report names at most maxCycles cycles with maxCycleIDs ids each.
	maxCycles, maxCycleIDs = 20, 10
)

// Import translates one source. The definition is nil when report.Unsupported
// is not empty. Report.Weakened lists the restrictions the definition drops:
// the caller decides whether that is allowed.
func Import(data []byte) (*graph.Definition, Report) {
	var report Report
	var definition *graph.Definition
	if root := readDocument(data, &report); root != nil {
		definition = translate(readSource(root, &report), data, &report)
	}
	report.Sort()
	if len(report.Unsupported) > 0 {
		return nil, report
	}
	return definition, report
}

type builder struct {
	source sourceGraph
	def    *graph.Definition
	report *Report
	ids    map[string]string // source node name -> node id
	nodes  map[string]*graph.NodeDefinition
	deps   map[string][]string // source node name -> names it depends on
	cycles int                 // dependency cycles found
	inputs map[string]string   // graph input id -> source input name
}

func translate(source sourceGraph, data []byte, report *Report) *graph.Definition {
	sum := sha256.Sum256(data)
	b := &builder{
		source: source, report: report, ids: map[string]string{}, nodes: map[string]*graph.NodeDefinition{},
		deps: map[string][]string{}, inputs: map[string]string{},
		def: &graph.Definition{
			SchemaVersion: graph.SchemaVersionV0,
			Inputs:        map[string]graph.InputDefinition{},
			Nodes:         map[string]graph.NodeDefinition{},
			Edges:         []graph.EdgeDefinition{},
			Outputs:       map[string]graph.OutputDefinition{},
		},
	}
	b.graphID()
	b.nodeIDs()
	for _, n := range source.nodes {
		b.node(n)
	}
	b.checkCycles()
	for name, node := range b.nodes {
		b.def.Nodes[b.ids[name]] = *node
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

// nodeIDs names every node first, so references resolve in any order.
func (b *builder) nodeIDs() {
	taken := map[string]string{}
	for _, n := range b.source.nodes {
		id, ok := identifier(n.name, "n-")
		if !ok {
			b.report.refuse(n.shown, "the node name has no ASCII letter or digit", "")
			b.ids[n.name] = ""
			continue
		}
		if other, dup := taken[id]; dup {
			b.report.refuse(n.shown, "nodes "+other+" and "+n.shown+" give the same node id "+id, "")
			b.ids[n.name] = ""
			continue
		}
		taken[id] = n.shown
		b.ids[n.name] = id
		b.nodes[n.name] = &graph.NodeDefinition{Type: "shell", TimeoutSeconds: n.timeout}
		if id != n.name {
			b.report.translate(n.shown, "node name", "node id "+id)
		}
	}
}

// nodeWiring collects what the placeholders and dependencies of one node need.
type nodeWiring struct {
	source   *sourceNode
	node     *graph.NodeDefinition
	inputEnv map[string]any
	envNames map[string]string // environment name -> what it carries
	uses     map[string]bool   // source names whose stdout the script reads
}

func (b *builder) node(n *sourceNode) {
	node, ok := b.nodes[n.name]
	if !ok {
		return
	}
	w := &nodeWiring{source: n, node: node, inputEnv: map[string]any{}, envNames: map[string]string{}, uses: map[string]bool{}}
	script := b.rewrite(w)
	for _, name := range n.dependsOn {
		b.order(w, name)
	}
	command, args := "/bin/sh", []any{"-c", script}
	if n.strict {
		command, args = "/bin/bash", []any{"-euo", "pipefail", "-c", script}
		b.report.translate(n.at("strict"), "strict: true", "/bin/bash -euo pipefail -c")
	}
	node.Config = graph.NodeConfig{"command": command, "args": args}
	if n.cwd != "" {
		node.Config["cwd"] = n.cwd
	}
	if len(w.inputEnv) > 0 {
		node.Config["input_env"] = w.inputEnv
	}
}

// rewrite replaces every supported placeholder of the script by a variable.
func (b *builder) rewrite(w *nodeWiring) string {
	script := w.source.script
	var out strings.Builder
	copied := 0
	for _, p := range scanPlaceholders(script) {
		variable := b.resolve(w, p)
		if variable == "" {
			continue
		}
		replacement := "${" + variable + "}"
		if p.quoting == unquoted {
			replacement = `"` + replacement + `"`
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
		line := 1 + w.source.skipped + strings.Count(w.source.script[:p.start], "\n")
		b.report.refuse(w.source.at("run"), reason+" (script line "+strconv.Itoa(line)+")", feature)
		return ""
	}
	stdout, input := stdoutRef.FindStringSubmatch(p.body), inputRef.FindStringSubmatch(p.body)
	switch {
	case p.body == "item":
		return refuse("{{ item }} needs a literal foreach", nextSlice)
	case stateRef.MatchString(p.body):
		return refuse("{{ nodes.X.state }} is not imported", "no feature")
	case stdout == nil && input == nil:
		return refuse("unsupported placeholder form; only {{ nodes.X.output.stdout }} and {{ inputs.k }} are imported", "no feature")
	case p.quoting == untracked:
		return refuse(p.why+" cannot be rewritten safely; rewrite that line so the placeholder is unquoted or in double quotes", "no feature")
	case stdout != nil:
		return b.useStdout(w, stdout[1])
	}
	return b.useInput(w, input[1])
}

func (b *builder) useStdout(w *nodeWiring, name string) string {
	id, ok := b.ids[name]
	if !ok {
		b.report.refuse(w.source.at("run"), "a placeholder names a node the source does not define", "")
		return ""
	}
	if id == "" {
		return "" // the node name is already refused
	}
	port, variable := "from_"+id+"_stdout", "AP_FROM_"+envPart(id)+"_STDOUT"
	if !b.claim(w, variable, "stdout of "+id) {
		return ""
	}
	if !w.uses[name] {
		w.uses[name] = true
		b.connect(w, edgeSpec{from: name, output: "stdout", input: port, valueType: graph.ValueTypeString})
		w.inputEnv[port] = variable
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
		addInput(w.node, port, graph.ValueTypeString)
		w.inputEnv[port] = variable
		b.def.GraphInputBindings = append(b.def.GraphInputBindings, graph.GraphInputBindingDefinition{
			From: graph.GraphInputReference("inputs." + id),
			To:   graph.NodeInputReference(b.ids[w.source.name] + ".inputs." + port),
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

// order adds the dependency of depends_on: nothing when the script already
// reads the node, else an exit_code edge (ADR-0069, alternative A).
func (b *builder) order(w *nodeWiring, name string) {
	id, ok := b.ids[name]
	if !ok {
		b.report.refuse(w.source.at("depends_on"), "depends_on names a node the source does not define", "")
		return
	}
	if id == "" {
		return // the node name is already refused
	}
	if w.uses[name] {
		b.report.translate(w.source.at("depends_on"), "depends_on "+id, "the stdout edge from "+id)
		return
	}
	b.connect(w, edgeSpec{from: name, output: "exit_code", input: "after_" + id, valueType: graph.ValueTypeNumber})
	b.report.translate(w.source.at("depends_on"), "depends_on "+id, "edge "+id+".outputs.exit_code to input after_"+id)
}

type edgeSpec struct {
	from, output, input string
	valueType           graph.ValueType
}

func (b *builder) connect(w *nodeWiring, e edgeSpec) {
	source := b.nodes[e.from]
	if source.Outputs == nil {
		source.Outputs = map[string]graph.PortDefinition{}
	}
	source.Outputs[e.output] = graph.PortDefinition{Type: e.valueType}
	addInput(w.node, e.input, e.valueType)
	b.def.Edges = append(b.def.Edges, graph.EdgeDefinition{
		From: graph.NodeOutputReference(b.ids[e.from] + ".outputs." + e.output),
		To:   graph.NodeInputReference(b.ids[w.source.name] + ".inputs." + e.input),
	})
	b.deps[w.source.name] = append(b.deps[w.source.name], e.from)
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
	b.def.Metadata = graph.Metadata{"import": record}
}
