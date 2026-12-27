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
)

// extent is the size and depth of a value with every alias expanded.
type extent struct{ size, depth int }

// measurer walks a document once. Only anchored nodes can be reached twice, so
// only they are remembered.
type measurer struct {
	limit int
	done  map[*yaml.Node]extent
	open  map[*yaml.Node]bool
}

// checkBounds keeps every later walk over the document finite: no value contains
// itself, and the expanded document stays limited in size and depth (ADR-0001).
// Text that is not YAML is left to the decoder, which reports it.
func checkBounds(data []byte) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil
	}
	m := measurer{limit: len(data) + maxAliasValues, done: map[*yaml.Node]extent{}, open: map[*yaml.Node]bool{}}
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

func (m *measurer) sum(n *yaml.Node) (extent, error) {
	total := extent{size: 1, depth: 1}
	for _, child := range n.Content {
		e, err := m.measure(child)
		if err != nil {
			return extent{}, err
		}
		total = extent{size: total.size + e.size, depth: max(total.depth, e.depth+1)}
		if total.size > m.limit {
			return extent{}, fmt.Errorf("line %d: aliases expand to too many values; write the values out or share fewer", n.Line)
		}
		if total.depth > maxDepth {
			return extent{}, fmt.Errorf("line %d: values are nested too deeply (limit %d)", n.Line, maxDepth)
		}
	}
	return total, nil
}
