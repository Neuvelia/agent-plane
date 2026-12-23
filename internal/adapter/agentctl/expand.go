package agentctl

import (
	"strconv"
	"strings"

	"agentplane/internal/domain/graph"
)

// The bounds of a graph with a foreach. A source without one is bounded by
// MaxSourceBytes alone.
const (
	maxNodes       = 500
	maxEdges       = 4000
	maxScriptBytes = 4 << 20
)

const itemBody = "item"

const independentItems = "the nodes of one foreach do not depend on each other and can run at the same time; add dependencies by hand if the source relied on their order"

// instance is one schema v0 node of a source node: the only one, or the one of
// a foreach item.
type instance struct {
	id       string
	position int // 1-based foreach position, 0 without foreach
	item     string
	node     *graph.NodeDefinition
}

// withinBounds refuses a foreach that would expand into too much graph.
func (b *builder) withinBounds() bool {
	nodes, bytes, expands := 0, 0, false
	for _, n := range b.source.nodes {
		count := max(len(n.items), 1)
		nodes += count
		bytes += count * len(n.script)
		expands = expands || n.foreach
	}
	b.expands = expands
	switch {
	case expands && nodes > maxNodes:
		b.report.refuse("nodes", "foreach expands to more than "+strconv.Itoa(maxNodes)+" nodes", "no feature")
	case expands && bytes > maxScriptBytes:
		b.report.refuse("nodes", "foreach expands to more than "+strconv.Itoa(maxScriptBytes)+" bytes of script", "no feature")
	default:
		return true
	}
	return false
}

// expand returns the instances of one node named id, or false after refusing an
// id that is taken or too long. taken maps an id to what it names.
func (b *builder) expand(n *sourceNode, id string, taken map[string]string) ([]instance, bool) {
	if !b.take(taken, id, n.shown) {
		return nil, false
	}
	if len(n.items) == 0 {
		return []instance{{id: id}}, true
	}
	instances := make([]instance, 0, len(n.items))
	for i, item := range n.items {
		position := "item #" + strconv.Itoa(i+1)
		suffix, ok := sanitized(item)
		itemID := id + "_" + suffix
		switch {
		case !ok:
			b.report.refuse(n.at("foreach"), position+" has no ASCII letter or digit for a node id", "no feature")
		case len(itemID) > maxIDLength:
			b.report.refuse(n.at("foreach"), position+" gives a node id longer than "+strconv.Itoa(maxIDLength)+" characters", "no feature")
		case b.take(taken, itemID, n.shown+" "+position):
			instances = append(instances, instance{id: itemID, position: i + 1, item: item})
			b.report.translate(n.at("foreach"), position, "node "+itemID)
		}
	}
	if len(instances) > 1 {
		b.report.warn(n.at("foreach"), independentItems)
	}
	return instances, len(instances) == len(n.items)
}

func (b *builder) take(taken map[string]string, id, what string) bool {
	if other, dup := taken[id]; dup {
		b.report.refuse(what, other+" and "+what+" give the same node id "+id, "")
		return false
	}
	taken[id] = what
	return true
}

// spliceItems replaces every {{ item }} that can only be read as the item
// itself: unquoted or in double quotes, and not joined to a variable name or a
// redirection. The other placeholders are then judged on the resulting script.
func (b *builder) spliceItems(w *nodeWiring) string {
	script := w.source.script
	if w.at.position == 0 {
		return script
	}
	var out strings.Builder
	copied := 0
	for _, p := range scanPlaceholders(script) {
		if p.body != itemBody {
			continue
		}
		if reason := unsafeSplice(script, p); reason != "" {
			b.refuseAt(w, script, p, "{{ item }} "+reason+" cannot be spliced safely; rewrite that line", "no feature")
			continue
		}
		out.WriteString(script[copied:p.start])
		out.WriteString(w.at.item)
		copied = p.end
		b.report.translate(w.source.at("run"), "{{ item }}", "the item of each node, spliced into the script as written in foreach")
	}
	out.WriteString(script[copied:])
	return out.String()
}

func unsafeSplice(script string, p placeholder) string {
	switch {
	case p.quoting == untracked:
		return "in " + p.why
	case afterVariable(script[:p.start]):
		return "right after a variable"
	case p.quoting == unquoted && beforeRedirection(script[p.end:]):
		return "right before a redirection"
	}
	return ""
}

// afterVariable reports script text that would take the item as part of a
// variable name. It reads back only over that name.
func afterVariable(before string) bool {
	i := len(before)
	for i > 0 && nameByte(before[i-1]) {
		i--
	}
	return i > 0 && before[i-1] == '$'
}

// beforeRedirection reports a < or > that would take a number in front of it as
// a file descriptor. A line continuation does not separate the two.
func beforeRedirection(after string) bool {
	for strings.HasPrefix(after, "\\\n") {
		after = after[2:]
	}
	return strings.HasPrefix(after, "<") || strings.HasPrefix(after, ">")
}
