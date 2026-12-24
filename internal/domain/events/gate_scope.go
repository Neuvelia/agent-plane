package events

// ReasonOutsideScope is the changed_files_scope reason of a check that saw a
// changed path outside the allowed paths, blocking (deny) or not (warn).
const ReasonOutsideScope = "changed_files_outside_scope"

// EvidencePaths lists the paths the evidence of a Check Result names, in its
// order, and reports whether further ones were counted and not listed.
func (p GateCheckPayload) EvidencePaths() (paths []string, omitted bool) {
	paths = []string{}
	for _, evidence := range p.Evidence {
		if evidence.Path != "" {
			paths = append(paths, evidence.Path)
		}
		omitted = omitted || evidence.Omitted > 0
	}
	return paths, omitted
}
