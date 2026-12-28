package runtime

import (
	"slices"

	"agentplane/internal/domain/blastradius"
	"agentplane/internal/domain/events"
)

// policyFacts is what the policy events of node runs recorded (F3.9d T5).
type policyFacts struct {
	// permissions is nil without a policy_evaluated record.
	permissions *blastradius.Permissions
	// outside reports an out_of_scope_write violation; stray are its paths.
	outside bool
	stray   []string
	// unobserved reports a paths.write scan window that could not be read.
	unobserved bool
}

// permissionsOf reads one policy_evaluated record. A network value without a
// request is network declared on. A requested paths.write that is
// unenforceable reached a run only through a root that could not hold it
// (preflight refuses it in enforce mode), so it may write outside.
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
		p.outside = true
		p.stray = append(p.stray, violation.Evidence...)
	case violation.Reason == events.PolicyReasonScanUnobserved && violation.Permission == events.PolicyPermissionPathsWrite:
		p.unobserved = true
	}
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
	if facts.outside {
		node.OutOfScope = &blastradius.OutOfScope{Paths: slices.Clone(facts.stray)}
	}
	node.Unobserved = facts.unobserved
}
