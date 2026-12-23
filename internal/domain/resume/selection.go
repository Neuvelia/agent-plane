package resume

import "fmt"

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

// selectNodes checks every flag against the classification: --retry names
// uncertain nodes, --approve and --reject name waiting human nodes, and each
// node is named at most once.
func selectNodes(selection Selection, classes map[string]class) (selected, error) {
	chosen := selected{retry: map[string]bool{}, decisions: map[string]bool{}}
	seen := map[string]bool{}
	groups := []struct {
		flag    string
		nodes   []string
		want    class
		problem string
		record  func(id string)
	}{
		{"--retry", selection.Retry, classUncertain, "is not uncertain; only a node that started without a recorded end can be retried", func(id string) { chosen.retry[id] = true }},
		{"--approve", selection.Approve, classWaiting, "is not waiting for an approval", func(id string) { chosen.decisions[id] = true }},
		{"--reject", selection.Reject, classWaiting, "is not waiting for an approval", func(id string) { chosen.decisions[id] = false }},
	}
	for _, group := range groups {
		for i, id := range group.nodes {
			got, known := classes[id]
			switch {
			case !known:
				return selected{}, &SelectionError{Flag: group.flag, Position: i + 1, Problem: "does not name a node of the graph"}
			case got != group.want:
				return selected{}, &SelectionError{Flag: group.flag, Position: i + 1, NodeID: id, Problem: group.problem}
			case seen[id]:
				return selected{}, &SelectionError{Flag: group.flag, Position: i + 1, NodeID: id, Problem: "is named by more than one flag"}
			}
			seen[id] = true
			group.record(id)
		}
	}
	return chosen, nil
}
