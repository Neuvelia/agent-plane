package resume

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// SelectionError reports a --retry, --approve or --reject flag that does not
// apply to the run. It is a usage error, not a refusal code.
type SelectionError struct {
	Flag string
	// Position is the 1-based position among the uses of Flag.
	Position int
	// NodeID is set only when the flag names a node of the graph; other text may
	// be a value typed in the wrong place and is never repeated.
	NodeID  string
	Problem string
}

func (e *SelectionError) Error() string {
	if e.NodeID == "" {
		return fmt.Sprintf("%s #%d %s", e.Flag, e.Position, e.Problem)
	}
	return fmt.Sprintf("%s #%d: node %q %s", e.Flag, e.Position, e.NodeID, e.Problem)
}

// selected is a validated Selection.
type selected struct {
	retry     map[string]bool
	decisions map[string]bool // node ID -> approve
}

// flagUse is every use of one flag and where its valid entries are recorded.
type flagUse struct {
	flag    string
	nodes   []string
	problem func(id string) string // empty when the flag applies to the node
	into    map[string]bool
	value   bool
}

// selectNodes checks every flag against the classification: --retry names
// uncertain nodes; --approve and --reject name human nodes that will ask or wait
// in this resume (F3.3-Q10). A node has at most one --retry and one decision.
func selectNodes(selection Selection, classes map[string]class, nodes map[string]graph.NodeDefinition) (selected, error) {
	chosen := selected{retry: map[string]bool{}, decisions: map[string]bool{}}
	retry := func(id string) string {
		if classes[id] != classUncertain {
			return "is not uncertain; only a node that started without a recorded end can be retried"
		}
		return ""
	}
	decide := func(id string) string { return chosen.decisionProblem(id, nodes[id].Type, classes[id]) }
	// --retry comes first: it makes an uncertain human node ask again.
	for _, use := range []flagUse{
		{"--retry", selection.Retry, retry, chosen.retry, true},
		{"--approve", selection.Approve, decide, chosen.decisions, true},
		{"--reject", selection.Reject, decide, chosen.decisions, false},
	} {
		if err := use.record(classes); err != nil {
			return selected{}, err
		}
	}
	return chosen, nil
}

func (u flagUse) record(classes map[string]class) error {
	for i, id := range u.nodes {
		if _, known := classes[id]; !known {
			return &SelectionError{Flag: u.flag, Position: i + 1, Problem: "does not name a node of the graph"}
		}
		problem := u.problem(id)
		if _, named := u.into[id]; named && problem == "" {
			problem = "is named by more than one such flag"
		}
		if problem != "" {
			return &SelectionError{Flag: u.flag, Position: i + 1, NodeID: id, Problem: problem}
		}
		u.into[id] = u.value
	}
	return nil
}

// decisionProblem says why a node takes no decision; empty when it does.
func (s selected) decisionProblem(id, nodeType string, c class) string {
	switch {
	case nodeType != nodeTypeHuman:
		return "is not a human node"
	case c == classKept || c == classSettled:
		return "has already ended"
	case c == classUncertain && !s.retry[id]:
		return "started without a recorded end; it can be decided only together with --retry"
	}
	return ""
}
