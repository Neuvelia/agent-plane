// Package permissions builds the permissions report of a graph (F3.9a T3,
// ADR-0029): for every node, which permissions the graph requests and, for the
// machine it would run on, whether each can be prevented, contained, delegated,
// detected or only recorded. It reads a definition and platform facts and
// performs no I/O; nothing here enforces anything.
package permissions

import (
	"context"

	"agentplane/internal/domain/events"
)

// Facts are what the machine can do, as reported by a Prober. The zero value
// means nothing is available, which is also what a failing probe yields.
type Facts struct {
	// Landlock is true when the kernel offers Landlock filesystem rules.
	Landlock bool
	// UserNamespaces is true when unprivileged user and network namespaces work.
	UserNamespaces bool
	// GitEvidence is true when Git-observed changes (F1.8) can be read here.
	GitEvidence bool
}

// Prober reports platform facts. It must be side-effect free and bounded.
type Prober interface {
	Probe(ctx context.Context) (Facts, error)
}

// Mechanisms names the enforcement the running build implements. A fact alone
// never makes a permission preventable, and a mechanism that is not built is
// never reported as available: the CLI composition root sets
// ShellLauncherChecks since T6a, together with the policy_blocked failure
// kind, because its Shell executor hands the run's launcher rules for
// `shell: off` and `commands` to the launcher T5 built in internal/shell
// (owner decision D2=A of #376, 2026-12-21, and D2=A of #407, 2026-12-22); T7 sets AgentWorktreeIntegrationChecks together with the
// integration refusal of an isolated Agent's out-of-scope change (owner
// decision 2026-12-22 on PR #401, the same rule for Agent writes); F3.9b adds
// the Landlock helper and the namespaces, and each flips one field.
type Mechanisms struct {
	ShellLauncherChecks            bool
	ShellWriteConfinement          bool
	ShellNetworkIsolation          bool
	AgentWorktreeIntegrationChecks bool
}

// ProbeFacts asks prober for facts. A probe that fails, or a nil prober, means
// nothing is available: the state is never assumed enforced.
func ProbeFacts(ctx context.Context, prober Prober) Facts {
	if prober == nil {
		return Facts{}
	}
	facts, err := prober.Probe(ctx)
	if err != nil {
		return Facts{}
	}
	return facts
}

// subject is one node as the decision table sees it.
type subject struct {
	nodeType  string
	worktree  bool // Agent with isolation: worktree
	facts     Facts
	mechanism Mechanisms
}

// state is the enforcement state of one requested permission on this machine,
// following the platform matrix of the spec (section D, "F3.9a consequences").
func (s subject) state(permission string) string {
	if s.nodeType == "agent" {
		return s.agentState(permission)
	}
	switch permission {
	case events.PolicyPermissionShell, events.PolicyPermissionCommands:
		if s.mechanism.ShellLauncherChecks {
			return events.PolicyStatePrevented // the launcher, on every platform
		}
		return events.PolicyStateUnenforceable // a build without the launcher check (D2=A of #376 and #407)
	case events.PolicyPermissionPathsWrite:
		if s.mechanism.ShellWriteConfinement && s.facts.Landlock {
			return events.PolicyStatePrevented
		}
		return s.afterTheFact()
	default:
		if s.mechanism.ShellNetworkIsolation && s.facts.UserNamespaces {
			return events.PolicyStatePrevented
		}
		return events.PolicyStateUnenforceable
	}
}

// agentState: network is unenforceable until the Codex pin exists (T10), shell
// and commands are unenforceable for an agent whose purpose is running commands.
// An isolated Agent's writes are contained only once T7 refuses an out-of-scope
// change at integration; until then nothing refuses it, so the request is
// unenforceable and never applied (owner decision 2026-12-22 on PR #401).
func (s subject) agentState(permission string) string {
	if permission != events.PolicyPermissionPathsWrite {
		return events.PolicyStateUnenforceable
	}
	if !s.worktree {
		return s.afterTheFact()
	}
	if s.mechanism.AgentWorktreeIntegrationChecks {
		return events.PolicyStateContained
	}
	return events.PolicyStateUnenforceable // until T7
}

// afterTheFact is the state of a write request nothing prevents: detected when
// Git evidence works on this host, unobserved otherwise. The spec narrows
// detected to a node whose cwd is inside a Git work tree; that per-node check
// is criterion A15 (T6b), so until then the state is host-level.
func (s subject) afterTheFact() string {
	if s.facts.GitEvidence {
		return events.PolicyStateDetected
	}
	return events.PolicyStateUnobserved
}

// applicable reports whether a mode-enforced state actually blocks or confines.
func applicable(state string) bool {
	return state == events.PolicyStatePrevented || state == events.PolicyStateContained || state == events.PolicyStateDelegated
}
