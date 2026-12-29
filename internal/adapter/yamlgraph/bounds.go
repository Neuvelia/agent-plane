package yamlgraph

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

const (
	// maxDepth bounds how deeply values may nest, counted through aliases.
	maxDepth = 200
	// maxAliasValues bounds how many values aliases may add to a document.
	maxAliasValues = 100_000
	// maxAliasBytes bounds how much text aliases may add to a document.
	maxAliasBytes = 8 << 20
	// maxBytesPerInputByte covers the escapes that are longer as text than as
	// written: "\L" is three bytes. So text without aliases is never refused.
	maxBytesPerInputByte = 2
)

// extent is the number of values, the bytes of their text and the depth of a
// value with every alias expanded.
type extent struct{ size, bytes, depth int }

// measurer walks a document once. Only anchored nodes can be reached twice, so
// only they are remembered.
type measurer struct {
	limit extent
	done  map[*yaml.Node]extent
	open  map[*yaml.Node]bool
}

// checkBounds keeps every later walk over the document finite: no value contains
// itself, and the expanded document stays limited in values, text and depth (ADR-0001).
// Text that is not YAML is left to the decoder, which reports it.
func checkBounds(data []byte) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil
	}
	limit := extent{size: len(data) + maxAliasValues, bytes: maxBytesPerInputByte*len(data) + maxAliasBytes, depth: maxDepth}
	m := measurer{limit: limit, done: map[*yaml.Node]extent{}, open: map[*yaml.Node]bool{}}
	if _, err := m.measure(&document); err != nil {
		return fmt.Errorf("parse graph definition: %w", err)
	}
	return nil
}

func (m *measurer) measure(n *yaml.Node) (extent, error) {
	if n.Kind == yaml.AliasNode {
		if m.open[n.Alias] {
			return extent{}, fmt.Errorf("line %d: an alias refers to a value that contains itself; remove the alias", n.Line)
		}
		return m.measure(n.Alias)
	}
	if known, ok := m.done[n]; ok {
		return known, nil
	}
	if n.Anchor != "" {
		m.open[n] = true
		defer delete(m.open, n)
	}
	total, err := m.sum(n)
	if err == nil && n.Anchor != "" {
		m.done[n] = total
	}
	return total, err
}

// textLength counts the text of a scalar and a tag that is written in the file.
// The library fills in the other tags itself; they are short and not repeated.
func textLength(n *yaml.Node) int {
	if n.Style&yaml.TaggedStyle != 0 {
		return len(n.Value) + len(n.Tag)
	}
	return len(n.Value)
}

func (m *measurer) sum(n *yaml.Node) (extent, error) {
	total := extent{size: 1, bytes: textLength(n), depth: 1}
	for _, child := range n.Content {
		e, err := m.measure(child)
		if err != nil {
			return extent{}, err
		}
		total = extent{size: total.size + e.size, bytes: total.bytes + e.bytes, depth: max(total.depth, e.depth+1)}
		if total.size > m.limit.size {
			return extent{}, fmt.Errorf("line %d: aliases expand to too many values; write the values out or share fewer", n.Line)
		}
		if total.bytes > m.limit.bytes {
			return extent{}, fmt.Errorf("line %d: aliases repeat too much text (limit %d MB); shorten the text or use its alias fewer times", child.Line, maxAliasBytes>>20)
		}
		if total.depth > m.limit.depth {
			return extent{}, fmt.Errorf("line %d: values are nested too deeply (limit %d)", n.Line, m.limit.depth)
		}
	}
	return total, nil
}
