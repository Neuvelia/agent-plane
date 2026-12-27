package agentctl

import (
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

const (
	maxTimeout   = 86400
	secretScheme = "secret://"
)

type sourceGraph struct {
	name  string
	nodes []*sourceNode // sorted by source name
}

type sourceNode struct {
	name, shown string
	kind        string
	script      string
	skipped     int // blank lines removed from the start of script
	strict      bool
	dependsOn   []string
	timeout     *int
	cwd         string
	workdir     string // --workdir, for a relative cwd
	joined      bool   // cwd was joined with workdir
	foreach     bool
	items       []string // the valid foreach items, as written
	prompt      string
	radius      any // blast_radius as written: 1-3 or L1-L3
}

// isControl reports characters that end a line in YAML or cannot be seen.
func isControl(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }

func (n *sourceNode) at(field string) string { return n.shown + "." + field }

// readSource reads the strict source model. Everything it cannot represent is
// refused in report; the model holds only what was understood. workdir resolves
// a relative cwd and is empty without --workdir.
func readSource(root *yaml.Node, workdir string, report *Report) sourceGraph {
	var source sourceGraph
	top, ok := entries(root)
	if !ok {
		report.refuse("source", "the source must be a mapping", "")
		return source
	}
	found := map[string]*yaml.Node{}
	for i, item := range top {
		switch item.key {
		case "version", "name", "nodes":
			found[item.key] = item.value
		default:
			report.refuse(shownName(item.key, "key", i+1), "unknown top-level key", "")
		}
	}
	checkVersion(found["version"], report)
	source.name = readName(found["name"], report)
	source.nodes = readNodes(found["nodes"], workdir, report)
	return source
}

func checkVersion(node *yaml.Node, report *Report) {
	if node != nil {
		if version, ok := integer(node); ok && version == 1 {
			return
		}
	}
	report.refuse("version", "version must be the integer 1", "")
}

func readName(node *yaml.Node, report *Report) string {
	if node == nil {
		report.refuse("name", "name is required: it becomes the graph id", "")
		return ""
	}
	name, ok := scalar(node, "!!str")
	switch {
	case !ok || name == "":
		report.refuse("name", "name must be a nonempty string", "")
	case strings.Contains(name, "{{"):
		report.refuse("name", "placeholders are supported only in run", "")
	case strings.ContainsFunc(name, isControl):
		report.refuse("name", "name must be a single line without control characters", "")
	case strings.Contains(name, secretScheme):
		report.refuse("name", "secret references are not imported", "")
	default:
		return name
	}
	return ""
}

func readNodes(node *yaml.Node, workdir string, report *Report) []*sourceNode {
	var items []entry
	ok := node != nil
	if ok {
		items, ok = entries(node)
	}
	if !ok || len(items) == 0 {
		report.refuse("nodes", "nodes must be a nonempty mapping", "")
		return nil
	}
	nodes := make([]*sourceNode, 0, len(items))
	for i, item := range items {
		n := &sourceNode{name: item.key, shown: shownName(item.key, "node", i+1), workdir: workdir}
		readNode(n, item.value, report)
		nodes = append(nodes, n)
	}
	return nodes
}

type keyReader func(n *sourceNode, value *yaml.Node, report *Report)

// nodeKeys are the node keys of the source format and the named refusals.
var nodeKeys = map[string]keyReader{
	"type":          func(*sourceNode, *yaml.Node, *Report) {}, // read first, by readNode
	"run":           shellOnly("run", readRun),
	"strict":        shellOnly("strict", readStrict),
	"depends_on":    readDependsOn,
	"timeout_s":     shellOnly("timeout_s", readTimeout),
	"cwd":           shellOnly("cwd", readCwd),
	"network":       shellOnly("network", readNetwork),
	"workdir":       shellOnly("workdir", readWorkdir),
	"foreach":       readForeach,
	"prompt":        humanOnly("prompt", readPrompt),
	"blast_radius":  humanOnly("blast_radius", readBlastRadius),
	"when":          refuseKey("when", "a conditional node is not imported; the graph would always run it", "no feature"),
	"run_always":    refuseKey("run_always", "schema v0 cannot run a node after a failure", "no feature"),
	"expect_status": refuseKey("expect_status", "not translated automatically; rewrite it as a test_command loop", "F1.4b"),
}

// shellOnly refuses the key on a human node.
func shellOnly(key string, read keyReader) keyReader {
	return func(n *sourceNode, value *yaml.Node, report *Report) {
		if n.kind == kindHuman {
			report.refuse(n.at(key), key+" is not imported on a human node", "no feature")
			return
		}
		read(n, value, report)
	}
}

// humanOnly refuses the key on any other node.
func humanOnly(key string, read keyReader) keyReader {
	return func(n *sourceNode, value *yaml.Node, report *Report) {
		if n.kind != kindHuman {
			report.refuse(n.at(key), key+" is imported only on a human node", "no feature")
			return
		}
		read(n, value, report)
	}
}

func readNode(n *sourceNode, value *yaml.Node, report *Report) {
	items, ok := entries(value)
	if !ok {
		report.refuse(n.shown, "a node must be a mapping", "")
		return
	}
	readType(n, items, report)
	for i, item := range items {
		checkText(n, item, i+1, report)
		read, known := nodeKeys[item.key]
		if !known {
			report.refuse(n.at(shownName(item.key, "key", i+1)), "unknown node key", "")
			continue
		}
		read(n, item.value, report)
	}
	if n.kind == kindShell && n.script == "" {
		report.refuse(n.at("run"), "a shell node needs a nonempty run string", "")
	}
}

// checkText refuses secret references anywhere and placeholders outside run.
func checkText(n *sourceNode, item entry, position int, report *Report) {
	location := n.at(shownName(item.key, "key", position))
	if holds(item.value, secretScheme) {
		report.refuse(location, "secret references are not imported; declare secrets and secret_env by hand", "no import mapping")
	}
	// A foreach over inputs is refused by its own reader.
	if item.key != "run" && item.key != "foreach" && holds(item.value, "{{") {
		report.refuse(location, "placeholders are supported only in run", "no feature")
	}
}

const (
	kindShell = "shell"
	kindHuman = "human"
)

var typeRefusals = map[string][2]string{
	"agent":  {"agent nodes are not imported", "F1.6b"},
	"remote": {"remote nodes are not imported", "no feature"},
}

func readType(n *sourceNode, items []entry, report *Report) {
	for _, item := range items {
		if item.key != "type" {
			continue
		}
		kind, _ := scalar(item.value, "!!str")
		if kind == kindShell || kind == kindHuman {
			n.kind = kind
			return
		}
		if refusal, ok := typeRefusals[kind]; ok {
			report.refuse(n.at("type"), refusal[0], refusal[1])
			return
		}
	}
	report.refuse(n.at("type"), "type must be shell, human, agent or remote", "")
}

func readRun(n *sourceNode, value *yaml.Node, report *Report) {
	script, ok := scalar(value, "!!str")
	switch {
	case !ok:
		report.refuse(n.at("run"), "run must be a string", "")
	case strings.ContainsRune(script, 0):
		report.refuse(n.at("run"), "run contains a NUL byte", "")
	default:
		trimScript(n, script, report)
	}
}

// trimScript drops blank space in front of the first command. The shell ignores
// it, and the YAML encoder of the graph cannot write such a string faithfully.
func trimScript(n *sourceNode, script string, report *Report) {
	n.script = strings.TrimLeft(script, " \t\n")
	if strings.HasPrefix(n.script, "\u2028") || strings.HasPrefix(n.script, "\u2029") {
		report.refuse(n.at("run"), "the script starts with a Unicode line separator, which the graph cannot store faithfully", "")
	}
	if removed := script[:len(script)-len(n.script)]; removed != "" {
		if strings.HasPrefix(n.script, "-") || strings.HasPrefix(n.script, "+") {
			report.refuse(n.at("run"), "without the blank space in front, the script would be read as an option", "")
		}
		n.skipped = strings.Count(removed, "\n")
		report.translate(n.at("run"), "leading blank space", "removed")
	}
}

func readStrict(n *sourceNode, value *yaml.Node, report *Report) {
	strict, ok := boolean(value)
	if !ok {
		report.refuse(n.at("strict"), "strict must be a boolean", "")
	}
	n.strict = strict
}

func readDependsOn(n *sourceNode, value *yaml.Node, report *Report) {
	if value.Kind != yaml.SequenceNode {
		report.refuse(n.at("depends_on"), "depends_on must be a list of node names", "")
		return
	}
	seen := map[string]bool{}
	for _, item := range value.Content {
		name, ok := scalar(item, "!!str")
		if !ok || seen[name] {
			report.refuse(n.at("depends_on"), "depends_on entries must be distinct node names", "")
			continue
		}
		seen[name] = true
		n.dependsOn = append(n.dependsOn, name)
	}
}

func readTimeout(n *sourceNode, value *yaml.Node, report *Report) {
	seconds, ok := integer(value)
	if !ok || seconds < 1 || seconds > maxTimeout {
		report.refuse(n.at("timeout_s"), "timeout_s must be whole seconds from 1 to "+strconv.Itoa(maxTimeout), "no feature")
		return
	}
	n.timeout = &seconds
	report.translate(n.at("timeout_s"), "timeout_s: "+strconv.Itoa(seconds), "timeout_seconds "+strconv.Itoa(seconds))
}

func readNetwork(n *sourceNode, value *yaml.Node, report *Report) {
	network, ok := boolean(value)
	if !ok {
		report.refuse(n.at("network"), "network must be a boolean", "")
		return
	}
	if !network {
		report.weaken(n.at("network"), "network: false")
		return
	}
	report.translate(n.at("network"), "network: true", "nothing: the graph does not restrict the network")
}

func readWorkdir(n *sourceNode, value *yaml.Node, report *Report) {
	if workdir, ok := scalar(value, "!!str"); !ok || workdir != "run" {
		report.refuse(n.at("workdir"), "only workdir: run is known", "no feature")
		return
	}
	report.weaken(n.at("workdir"), "workdir: run")
}

// refuseKey refuses the key named key, whatever its value.
func refuseKey(key, reason, feature string) keyReader {
	return func(n *sourceNode, _ *yaml.Node, report *Report) {
		report.refuse(n.at(key), reason, feature)
	}
}
