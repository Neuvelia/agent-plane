package resume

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
	if !facts.Integration.Observed {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: "the integration ref of the run could not be read"}
	}
	kept := h.keptTip(classes)
	if facts.Integration.Tip == kept {
		return nil, nil
	}
	if !uncertainUnitAhead(facts.Integration, classes, firstNonEmpty(kept, h.baseSHA)) {
		return nil, &Refusal{Code: CodeWorkspaceMissing, Detail: "the integration ref is not in a state the event log explains; it was left unchanged"}
	}
	return &IntegrationReset{From: facts.Integration.Tip, To: kept}, nil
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
