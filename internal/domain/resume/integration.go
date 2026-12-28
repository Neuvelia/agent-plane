package resume

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// IntegrationReset moves the integration ref back to the last commit of kept
// work with a compare-and-swap.
type IntegrationReset struct {
	// From is the tip the ref must still have.
	From string
	// To is the kept tip; empty means the ref is deleted.
	To string
}

// checkWorkspace refuses a missing workspace and an integration ref in a state
// the log cannot explain (F3.3 FR6). It returns the reset the plan needs, or nil.
func checkWorkspace(h *history, classes map[string]class, facts Facts) (*IntegrationReset, error) {
	if !facts.Workspace {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: "the workspace of the run no longer exists"}
	}
	if problem := blockedBy(classes, facts.Integration); problem != "" {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: problem}
	}
	if !facts.Integration.Observed {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: "the integration ref of the run could not be read"}
	}
	kept := h.keptTip(classes)
	if facts.Integration.Tip == kept {
		return nil, nil
	}
	if !uncertainUnitAhead(facts.Integration, classes, firstNonEmpty(kept, h.baseSHA)) {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: unexplainedRef(facts.Integration, kept)}
	}
	return &IntegrationReset{From: facts.Integration.Tip, To: kept}, nil
}

// unexplainedRef names the ref, what it points to and what was expected.
func unexplainedRef(ref IntegrationRef, kept string) string {
	name, seen, expected := "the integration ref", "does not exist", "no ref"
	if ref.Ref != "" {
		name += " " + ref.Ref
	}
	if ref.Tip != "" {
		seen = "points to " + ref.Tip
	}
	if kept != "" {
		expected = "commit " + kept
	}
	return fmt.Sprintf("%s is not in a state the event log explains: it %s, expected %s (or one merge of an interrupted node on top of the kept work); it was left unchanged", name, seen, expected)
}

// keptTip is the commit of the last integration whose node run is kept; empty
// when no kept node was integrated, and then the ref should not exist.
func (h *history) keptTip(classes map[string]class) string {
	tip := ""
	for _, i := range h.integrations {
		if classes[i.nodeID] == classKept && h.nodes[i.nodeID].nodeRunID == i.nodeRunID {
			tip = i.commit
		}
	}
	return tip
}

// uncertainUnitAhead reports whether the ref is exactly one merge commit ahead
// of previous and that commit merged the unit ref of an uncertain node: the
// crash came between the ref update and the node's recorded success.
func uncertainUnitAhead(ref IntegrationRef, classes map[string]class, previous string) bool {
	if ref.Tip == "" || previous == "" || len(ref.TipParents) != 2 || ref.TipParents[0] != previous {
		return false
	}
	for id, commit := range ref.UnitTips {
		if classes[id] == classUncertain && commit != "" && commit == ref.TipParents[1] {
			return true
		}
	}
	return false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// blockedBy is why the refs of the run cannot be written by the nodes that will
// run, the first by node ID; empty when nothing stands in the way.
func blockedBy(classes map[string]class, ref IntegrationRef) string {
	if ref.Problem != "" {
		return ref.Problem
	}
	for _, id := range slices.Sorted(maps.Keys(ref.BlockedUnits)) {
		if c := classes[id]; c == classPending || c == classUncertain {
			return "node " + id + ": " + ref.BlockedUnits[id]
		}
	}
	return ""
}

// Isolation is what the log records about the isolated units of a run.
type Isolation struct {
	// SourceRoot and BaseSHA are those of the first worktree the log records;
	// both are empty when none was prepared. They are untrusted text.
	SourceRoot, BaseSHA string
	// KeptTip is the integration commit of the last kept unit, empty without one.
	KeptTip string
	// Kept lists the integrated units of kept nodes in integration order.
	Kept []KeptUnit
}

// KeptUnit is one integrated unit of a kept node.
type KeptUnit struct{ NodeID, UnitCommit string }

// IsolationOf reads the source repository and base commit a log records. They
// are empty when no worktree was prepared.
func IsolationOf(log []events.Event) (sourceRoot, baseSHA string) {
	for _, e := range log {
		if p, ok := e.Payload.(events.WorkspacePreparedPayload); ok {
			return p.SourceRoot, p.BaseSHA
		}
	}
	return "", ""
}

func (h *history) isolation(classes map[string]class) Isolation {
	recorded := Isolation{SourceRoot: h.sourceRoot, BaseSHA: h.baseSHA, KeptTip: h.keptTip(classes)}
	for _, i := range h.integrations {
		if classes[i.nodeID] == classKept && h.nodes[i.nodeID].nodeRunID == i.nodeRunID {
			recorded.Kept = append(recorded.Kept, KeptUnit{NodeID: i.nodeID, UnitCommit: i.unitCommit})
		}
	}
	return recorded
}
