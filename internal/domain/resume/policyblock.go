package resume

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// A node run that the execution policy blocked in enforce mode has its outcome,
// also when the process died before node_finished. A new node run starts a new
// scan window, which would not see what the old one left, so it could turn the
// recorded red result green (ADR-0070 decision 3, amendment 2026-12-27).

// policyFacts is what the log says about the execution policy of one node run.
type policyFacts struct {
	// enforced reports a policy_evaluated in enforce mode.
	enforced bool
	// block is the violation that blocked the node run; nil when none did.
	block *events.PolicyViolationPayload
}

// observe folds one event of the node run. A block is recorded as up to three
// events (the red secret_in_workspace check, the blocked policy_violation, the
// red execution_policy check), and the log can end after any of them. In audit
// mode the first one has no consequence and the other two do not exist.
func (f *policyFacts) observe(e events.Event) {
	switch p := e.Payload.(type) {
	case events.PolicyEvaluatedPayload:
		f.enforced = p.Mode == events.PolicyModeEnforce
	case events.PolicyViolationPayload:
		if p.Outcome == events.PolicyOutcomeBlocked {
			f.block = &p
		}
	case events.GateCheckPayload:
		if f.block == nil && p.Verdict == events.CheckRed {
			f.block = f.blockOf(p)
		}
	}
}

// blockOf is the violation behind a red policy check, or nil for a check that
// blocks nothing.
func (f *policyFacts) blockOf(check events.GateCheckPayload) *events.PolicyViolationPayload {
	block := &events.PolicyViolationPayload{Outcome: events.PolicyOutcomeBlocked}
	switch {
	case check.Kind == events.CheckExecutionPolicy:
		block.Reason = check.Reason
	case check.Kind == events.CheckSecretInWorkspace && f.enforced:
		block.Reason = events.PolicyReasonSecretInWorkspace
	default:
		return nil
	}
	for _, evidence := range check.Evidence {
		if evidence.Path != "" {
			block.Evidence = append(block.Evidence, evidence.Path)
		}
		block.Omitted += evidence.Omitted
	}
	slices.Sort(block.Evidence)
	block.Evidence = slices.Compact(block.Evidence)
	return block
}

// checkPolicyBlocks refuses a resume that would have to run a blocked node
// again. uncertain is sorted.
func checkPolicyBlocks(h *history, uncertain []string) error {
	nodes, paths, found, advice := []string{}, []LeftoverPath{}, []string{}, []string{}
	for _, id := range uncertain {
		block := h.nodes[id].policy.block
		if block == nil {
			continue
		}
		nodes = append(nodes, id)
		found = append(found, "node "+id+": "+violationText(*block))
		if text := policyAdvice(block.Reason); !slices.Contains(advice, text) {
			advice = append(advice, text)
		}
		if block.Reason == events.PolicyReasonSecretInWorkspace {
			for _, path := range block.Evidence {
				paths = append(paths, LeftoverPath{NodeID: id, Path: path})
			}
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	return &Refusal{Code: CodePolicyBlocked, Nodes: nodes, Paths: paths, Detail: "the execution policy had blocked nodes before the run was interrupted, so they cannot run again (" +
		strings.Join(found, "; ") + "). " + strings.Join(advice, ". ") + ". Then start a new run; this one stays interrupted"}
}

// violationText names the recorded reason and evidence. The evidence was
// redacted when it was recorded.
func violationText(block events.PolicyViolationPayload) string {
	text := block.Reason
	if len(block.Evidence) > 0 {
		text += " " + quotedPaths(block.Evidence)
	}
	if block.Omitted > 0 {
		text += fmt.Sprintf(" (%d more not recorded)", block.Omitted)
	}
	return text
}

// policyAdvice says what to do about the cause of a block.
func policyAdvice(reason string) string {
	switch reason {
	case events.PolicyReasonSecretInWorkspace:
		return "Remove the value of the secret from the named files and replace the secret if others could read them; if the node wrote it, change the node so that it does not"
	case events.PolicyReasonScanUnobserved:
		return "Give the node a workspace that can be observed: a cwd at the root of a Git work tree that has a commit, or isolation: worktree"
	case events.PolicyReasonOutOfScopeWrite:
		return "Widen paths.write of the node, or change the node so that it writes only inside it"
	case events.PolicyReasonLaunchRefused:
		return "Change the command or the policy of the node"
	}
	return "Correct what the policy refused"
}
