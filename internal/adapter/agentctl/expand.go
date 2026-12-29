package agentctl

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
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
		nodes += max(len(n.items), 1)
		bytes += splicedBytes(n)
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

// splicedBytes is the script of every instance of n after the splice, without
// building it.
func splicedBytes(n *sourceNode) int {
	if len(n.items) == 0 {
		return len(n.script)
	}
	places, placeholders := 0, 0
	for _, p := range scanPlaceholders(n.script) {
		if p.body == itemBody {
			places, placeholders = places+1, placeholders+p.end-p.start
		}
	}
	total := 0
	for _, item := range n.items {
		total += len(n.script) - placeholders + places*len(item)
	}
	return total
}

// claimed is what holds one node id.
type claimed struct {
	what    string
	foreach string // the foreach location, for the node of an item
}

// expand returns the instances of one node named id. A refused id still gets
// its instance, so the script and the dependencies are judged too: a refusal
// means no graph is written.
func (b *builder) expand(n *sourceNode, id string, taken map[string]claimed) []instance {
	if !n.foreach {
		b.take(taken, id, claimed{what: n.shown})
		return []instance{{id: id}}
	}
	if len(n.items) == 0 {
		// The list is refused; a stand-in item lets the script be judged.
		b.take(taken, id, claimed{what: n.shown})
		return []instance{{id: id, position: 1, item: "x"}}
	}
	// The bare id stays reserved, though the graph holds no node of that name.
	b.take(taken, id, claimed{what: n.shown})
	instances := make([]instance, 0, len(n.items))
	for i, item := range n.items {
		instances = append(instances, b.expandItem(n, instance{id: id, position: i + 1, item: item}, taken))
	}
	if len(instances) > 1 {
		b.report.warn(n.at("foreach"), independentItems)
	}
	return instances
}

// expandItem completes the node id of one item. at.id is the id of n.
func (b *builder) expandItem(n *sourceNode, at instance, taken map[string]claimed) instance {
	position := "item #" + strconv.Itoa(at.position)
	suffix, ok := sanitized(at.item)
	at.id += "_" + suffix
	switch {
	case !ok:
		b.report.refuse(n.at("foreach"), position+" has no ASCII letter or digit for a node id", "no feature")
	case len(at.id) > maxIDLength:
		b.report.refuse(n.at("foreach"), position+" gives a node id longer than "+strconv.Itoa(maxIDLength)+" characters", "no feature")
	default:
		b.take(taken, at.id, claimed{what: n.shown + " " + position, foreach: n.at("foreach")})
		b.report.translate(n.at("foreach"), position, "node "+at.id)
	}
	if n.timeout != nil {
		b.report.warn(n.at("timeout_s"), timeoutPerItem)
	}
	return at
}

// take refuses an id that is already held, naming both holders.
func (b *builder) take(taken map[string]claimed, id string, by claimed) {
	other, dup := taken[id]
	if !dup {
		taken[id] = by
		return
	}
	location := cmp.Or(by.foreach, other.foreach, by.what)
	b.report.refuse(location, other.what+" and "+by.what+" give the same node id "+id, "")
}

// spliceItems replaces every {{ item }} that unsafeSplice accepts, so the
// shell reads the item as literal text. The other placeholders are then judged
// on the resulting script.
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
		if reason := unsafeSplice(script, p, w.at.item); reason != "" {
			b.refuseAt(w, script, p, "{{ item }} "+reason+" cannot be spliced safely; put the whole word in double quotes or rewrite that line", "no feature")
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
