package runtime

import (
	"math"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// policyFacts is what the policy events of node runs recorded (F3.9d T5).
type policyFacts struct {
	// permissions is nil without a policy_evaluated record.
	permissions *blastradius.Permissions
	// stray holds the out_of_scope_write violations; nil without one.
	stray *blastradius.OutOfScope
	// unobserved reports a paths.write scan window that could not be read.
	unobserved bool
}

// permissionsOf reads one policy_evaluated record. A network value without a
// request is network declared on. A requested paths.write that is
// unenforceable was not held: a root that could not hold it (audit mode), or an
// isolated Agent run by a build without the integration check, which includes
// a CLI before #494. The record cannot tell these apart, so each may write
// outside; the last two are an accepted overstatement.
func permissionsOf(record events.PolicyEvaluatedPayload) blastradius.Permissions {
	facts := blastradius.Permissions{Secrets: len(record.Secrets) > 0}
	held := 0
	for _, p := range record.Permissions {
		switch p.Name {
		case events.PolicyPermissionNetwork:
			facts.Network = !p.Requested && len(p.Value) > 0
		case events.PolicyPermissionPathsWrite:
			facts.WritesOutsideWorkspace = p.Requested && p.State == events.PolicyStateUnenforceable
		default:
			continue
		}
		if p.Requested && p.Applied {
			held++
		}
	}
	facts.Unheld = held != 2 // both network and paths.write
	return facts
}

// mergePermissions keeps every fact of both records; a nil one has none.
func mergePermissions(known *blastradius.Permissions, more blastradius.Permissions) *blastradius.Permissions {
	if known != nil {
		more.Network = more.Network || known.Network
		more.Secrets = more.Secrets || known.Secrets
		more.WritesOutsideWorkspace = more.WritesOutsideWorkspace || known.WritesOutsideWorkspace
		more.Unheld = more.Unheld || known.Unheld
	}
	return &more
}

func (p *policyFacts) evaluated(record blastradius.Permissions) {
	p.permissions = mergePermissions(p.permissions, record)
}

// violated records a violation the table has a row for; secret_in_workspace and
// launch_refused are not rows.
func (p *policyFacts) violated(violation events.PolicyViolationPayload) {
	switch {
	case violation.Reason == events.PolicyReasonOutOfScopeWrite:
		p.stray = mergeOutOfScope(p.stray, violation.Evidence, violation.Omitted)
	case violation.Reason == events.PolicyReasonScanUnobserved && violation.Permission == events.PolicyPermissionPathsWrite:
		p.unobserved = true
	}
}

// mergeOutOfScope adds one recorded violation: its paths, whether it lists
// none, and how many it left out.
func mergeOutOfScope(known *blastradius.OutOfScope, paths []string, omitted uint64) *blastradius.OutOfScope {
	if known == nil {
		known = &blastradius.OutOfScope{}
	}
	known.Paths = append(known.Paths, paths...)
	known.Pathless = known.Pathless || len(paths) == 0
	known.Omitted += int(min(omitted, uint64(math.MaxInt32-min(known.Omitted, math.MaxInt32))))
	return known
}

// cloneOutOfScope returns a copy that shares no slice; nil stays nil.
func cloneOutOfScope(known *blastradius.OutOfScope) *blastradius.OutOfScope {
	if known == nil {
		return nil
	}
	copied := *known
	copied.Paths = slices.Clone(known.Paths)
	return &copied
}

// policyOf returns the policy facts of node id; the caller holds the mutex.
func (f *blastFacts) policyOf(id string) *policyFacts {
	if f.policy == nil {
		f.policy = map[string]*policyFacts{}
	}
	if f.policy[id] == nil {
		f.policy[id] = &policyFacts{}
	}
	return f.policy[id]
}

// recordedPolicy adds the policy facts of node's own node run to node.
func (f *blastFacts) recordedPolicy(node *blastradius.Node) {
	f.mu.Lock()
	defer f.mu.Unlock()
	facts := f.policy[node.ID]
	if facts == nil {
		return
	}
	if facts.permissions != nil {
		permissions := *facts.permissions
		node.Permissions = &permissions
	}
	node.OutOfScope = cloneOutOfScope(facts.stray)
	node.Unobserved = facts.unobserved
}
