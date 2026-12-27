package api

// targetProblem says why a start does not name exactly one graph, or "".
func (b startBody) targetProblem() string {
	if (b.GraphPath == "") == (b.GraphGrant == "") {
		return "exactly one of graph_path and graph_grant is required"
	}
	if b.GraphVersion != "" && b.GraphGrant == "" {
		return "graph_version is accepted with graph_grant only"
	}
	return ""
}
