package graph

// Ancestors returns the ids of the nodes that id depends on through edges,
// transitively; id itself is not among them. Edges whose references do not
// parse are ignored; they are reported by Validate.
func Ancestors(def *Definition, id string) map[string]bool {
	producers := map[string][]string{}
	for _, e := range def.Edges {
		from, okFrom := parseNodeOutputReference(string(e.From))
		to, okTo := parseNodeInputReference(string(e.To))
		if okFrom && okTo {
			producers[to.nodeID] = append(producers[to.nodeID], from.nodeID)
		}
	}
	found := map[string]bool{}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		for _, from := range producers[queue[0]] {
			if from != id && !found[from] {
				found[from] = true
				queue = append(queue, from)
			}
		}
	}
	return found
}
