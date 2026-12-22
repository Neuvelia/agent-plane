package blastradius

import "slices"

// Dependencies maps a node ID to the IDs of its direct upstream nodes.
type Dependencies map[string][]string

// Covered returns, sorted, every transitive upstream node of the Human node
// human that is not already behind an earlier Human node on the same path
// (F3.9d FR3). humans holds the IDs of the graph's Human nodes: an earlier
// Human node is covered itself, but the walk does not pass it. A node reached
// by any path free of earlier Human nodes is covered, so an
// agent -> gate -> human or agent -> shell -> human chain covers the producer.
func (d Dependencies) Covered(human string, humans map[string]bool) []string {
	seen := map[string]bool{}
	pending := slices.Clone(d[human])
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[id] || id == human {
			continue
		}
		seen[id] = true
		if !humans[id] {
			pending = append(pending, d[id]...)
		}
	}
	covered := make([]string, 0, len(seen))
	for id := range seen {
		covered = append(covered, id)
	}
	slices.Sort(covered)
	return covered
}
