// Package permissions builds the permissions report of a graph (F3.9a T3,
// ADR-0029): for every node, which permissions the graph requests and, for the
// machine it would run on, whether each can be prevented, contained, delegated,
// detected or only recorded. It reads a definition and platform facts and
// performs no I/O; nothing here enforces anything.
package permissions

import (
	"context"
	"strings"
	"sync"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The node types that have permissions.
const (
	nodeTypeShell = "shell"
	nodeTypeAgent = "agent"
)

// Facts are what the machine can do, as reported by a Prober. The zero value
// means nothing is available, which is also what a failing probe yields.
type Facts struct {
	// Landlock is true when the kernel offers the Landlock filesystem rules the
	// confinement needs (confine.MinimumABI).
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
// decision 2026-12-22 on PR #401, the same rule for Agent writes); F3.9b T8 sets
// ShellWriteConfinement with the Landlock helper, and T9 sets
// ShellNetworkIsolation with the start in new namespaces; F3.9f sets
// ShellCheckConfinement, since its Gate holds a loop's test_command to the same
// paths.write and network.
type Mechanisms struct {
	ShellLauncherChecks            bool
	ShellWriteConfinement          bool
	ShellNetworkIsolation          bool
	ShellCheckConfinement          bool
	AgentWorktreeIntegrationChecks bool
}

// Machine is what a report is decided against: the host's facts, the
// mechanisms this build implements and the nodes whose writes Git evidence can
// observe.
type Machine struct {
	Facts      Facts
	Mechanisms Mechanisms
	// WorkTrees holds the IDs of the Shell and Agent nodes whose root is a Git
	// work tree (ObserveWorkTrees). An absent node is unobserved.
	WorkTrees map[string]bool
	// Idle lists the nodes a resume keeps: they do not execute, so their secret
	// is not delivered and needs no scan.
	Idle []string
}

// observes reports whether Git evidence is expected to show what node id
// changed. Where it is not, the node's scan window cannot open (F3.8
// requirement 13).
func (m Machine) observes(id string) bool {
	return m.Facts.GitEvidence && m.WorkTrees[id]
}

// WorkTreeProber tells whether F1.8 Git evidence can observe the writes made
// in a node's directory. It must be side-effect free and bounded.
type WorkTreeProber interface {
	// WorkTreeRoot reports whether dir, resolved against the runner's working
	// directory and through symbolic links, is the root of a non-bare Git work
	// tree with a commit, as F1.8 resolves a workspace, whose index Git evidence
	// can capture (no submodule, no unresolved merge); a subdirectory is not.
	// An empty dir is the runner's working directory. Any failure is false.
	WorkTreeRoot(ctx context.Context, dir string) bool
}

// ObserveWorkTrees decides, per Shell and Agent node, whether its writes land
// in a Git work tree: the Shell cwd or the Agent workspace is asked of prober,
// once per distinct directory, and an isolated node (isolation: worktree) works
// in a linked Git worktree by construction. A nil prober observes nothing but
// isolated nodes. A directory not reached before ctx ends is not observed.
func ObserveWorkTrees(ctx context.Context, definition *graph.Definition, prober WorkTreeProber) map[string]bool {
	observed := map[string]bool{}
	waiting := map[string][]string{} // directory to the IDs of its nodes
	for id, node := range definition.Nodes {
		key := rootKey(node.Type)
		if key == "" {
			continue
		}
		if node.Config["isolation"] == "worktree" {
			observed[id] = true
			continue
		}
		if prober != nil {
			dir, _ := node.Config[key].(string)
			waiting[dir] = append(waiting[dir], id)
		}
	}
	for dir, root := range askWorkTrees(ctx, prober, waiting) {
		for _, id := range waiting[dir] {
			observed[id] = root
		}
	}
	return observed
}

// workTreeWorkers bounds the directories asked at once (as ADR-0073).
const workTreeWorkers = 4

// askWorkTrees asks prober about each directory, workTreeWorkers at a time, and
// waits for every answer. Once ctx ends nothing more is asked and the answer is
// false: an unreached directory is never reported as better than unobserved.
func askWorkTrees(ctx context.Context, prober WorkTreeProber, directories map[string][]string) map[string]bool {
	var mu sync.Mutex
	var wg sync.WaitGroup
	roots := make(map[string]bool, len(directories))
	slots := make(chan struct{}, workTreeWorkers)
	for dir := range directories {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			root := ctx.Err() == nil && prober.WorkTreeRoot(ctx, dir)
			mu.Lock()
			roots[dir] = root
			mu.Unlock()
		}(dir)
	}
	wg.Wait()
	return roots
}

// rootKey is the config key holding the directory a node writes in.
func rootKey(nodeType string) string {
	switch nodeType {
	case nodeTypeShell:
		return "cwd"
	case nodeTypeAgent:
		return "workspace"
	}
	return ""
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

// NetworkSkipper is a Prober that can leave the network untried.
type NetworkSkipper interface {
	WithoutNetwork() Prober
}

// ProbeFactsFor is ProbeFacts for one graph. The network is tried only when a
// Shell node asks for network: off: nothing else reads that fact, and finding
// it out starts a process.
func ProbeFactsFor(ctx context.Context, prober Prober, definition *graph.Definition) Facts {
	if skipper, ok := prober.(NetworkSkipper); ok && !asksNoNetwork(definition) {
		prober = skipper.WithoutNetwork()
	}
	return ProbeFacts(ctx, prober)
}

// asksNoNetwork reports whether a Shell node of definition asks for network:
// off. A policy that cannot be read counts as asking.
func asksNoNetwork(definition *graph.Definition) bool {
	for id, node := range definition.Nodes {
		if node.Type != nodeTypeShell {
			continue
		}
		effective, err := graph.NodePolicy(definition, id)
		if err != nil || effective.Network == graph.ToggleOff {
			return true
		}
	}
	return false
}

// subject is one node as the decision table sees it.
type subject struct {
	nodeType string
	mode     string // the effective mode: audit or enforce
	worktree bool   // Agent with isolation: worktree
	workTree bool   // the node's writes land in a Git work tree F1.8 can read
	// confinable is true for a Shell node whose paths.write the kernel can hold
	// exactly (confinableWrites).
	confinable bool
	// offline is true for a Shell node that asks for network: off and whose
	// whole work that would cover (covered).
	offline   bool
	facts     Facts
	mechanism Mechanisms
}

// state is the enforcement state of one requested permission on this machine,
// following the platform matrix of the spec (section D, "F3.9a consequences").
func (s subject) state(permission string) string {
	if s.nodeType == nodeTypeAgent {
		return s.agentState(permission)
	}
	switch permission {
	case events.PolicyPermissionShell, events.PolicyPermissionCommands:
		if s.mechanism.ShellLauncherChecks {
			return events.PolicyStatePrevented // the launcher, on every platform
		}
		return events.PolicyStateUnenforceable // a build without the launcher check (D2=A of #376 and #407)
	case events.PolicyPermissionPathsWrite:
		if s.mode == events.PolicyModeEnforce && s.mechanism.ShellWriteConfinement && s.facts.Landlock && s.confinable {
			return events.PolicyStatePrevented
		}
		return s.unconfined(s.afterTheFact())
	default:
		if s.mode == events.PolicyModeEnforce && s.offline && s.mechanism.ShellNetworkIsolation && s.facts.UserNamespaces {
			return events.PolicyStatePrevented
		}
		return s.unconfined(events.PolicyStateUnobserved) // nothing sees a connection
	}
}

// covered reports whether holding a Shell node's own command covers all the node
// runs from the graph: a test_command Gate runs a second command, which this
// build may or may not hold as well.
func covered(node graph.NodeDefinition, mechanisms Mechanisms) bool {
	return mechanisms.ShellCheckConfinement || node.Loop == nil || node.Loop.Gate.Config["kind"] != "test_command"
}

// confinableWrites reports whether the kernel can hold exactly what a Shell node
// requests (ADR-0094): every pattern names a directory, because a rule for one
// file could not let the node create or replace it; and the node works in its
// own cwd, since the patterns of an isolated node start at its worktree.
func confinableWrites(node graph.NodeDefinition, writes graph.PathSet) bool {
	if node.Config["isolation"] == "worktree" {
		return false
	}
	for _, rule := range writes.Rules {
		if !strings.HasSuffix(rule, "/") {
			return false
		}
	}
	return true
}

// unconfined is the state of a Shell request that nothing prevents: enforce
// mode cannot hold it, so it is unenforceable and fails preflight
// (policy_unenforceable); audit mode records what the machine can still see
// ("F3.9a consequences": writes detected or unobserved, network unobserved).
func (s subject) unconfined(audit string) string {
	if s.mode == events.PolicyModeEnforce {
		return events.PolicyStateUnenforceable
	}
	return audit
}

// agentState: network is unenforceable until the Codex pin exists (T10), shell
// and commands are unenforceable for an agent whose purpose is running commands.
// An isolated Agent's writes are contained by a build that refuses an
// out-of-scope change at integration (T7); one that does not reports the
// request unenforceable and never applies it (owner decision 2026-12-22 on PR
// #401).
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
	return events.PolicyStateUnenforceable
}

// afterTheFact is the state of a write request nothing prevents: detected when
// Git evidence works on this host and the node's root is a Git work tree that
// F1.8 can read (criterion A15, #399), unobserved otherwise.
func (s subject) afterTheFact() string {
	if s.facts.GitEvidence && s.workTree {
		return events.PolicyStateDetected
	}
	return events.PolicyStateUnobserved
}

// applicable reports whether a mode-enforced state actually blocks or confines.
func applicable(state string) bool {
	return state == events.PolicyStatePrevented || state == events.PolicyStateContained || state == events.PolicyStateDelegated
}
