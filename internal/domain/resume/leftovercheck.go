package resume

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// retriedLeftovers is what the record and Git say about one retried node.
type retriedLeftovers struct {
	nodeID  string
	entries []RetryLeftover
	state   LeftoverState
	// accepted are the accepted node runs of the node's workspace.
	accepted []acceptedRun
}

// checkLeftovers refuses a retry while what an abandoned node run changed
// outside its scope still differs from its baseline, and otherwise returns what
// that comparison cannot rule out.
func checkLeftovers(log []events.Event, facts Facts, retried []string) ([]Warning, error) {
	nodes, err := observedLeftovers(log, facts, retried)
	if err != nil || len(nodes) == 0 {
		return nil, err
	}
	paths := []LeftoverPath{}
	for _, node := range nodes {
		for _, path := range node.checked(node.state.Paths) {
			paths = append(paths, LeftoverPath{NodeID: node.nodeID, Path: path, AcceptedBy: acceptedBy(node.accepted, path)})
		}
	}
	if len(paths) > 0 {
		return nil, refuseScopeViolation(paths, nodes)
	}
	return leftoverWarnings(nodes), nil
}

// checked drops, sorted and once each, the paths that no record names and an
// accepted node run may have changed: they cannot be told from accepted work,
// which the baseline commit may not contain.
func (n retriedLeftovers) checked(observed []string) []string {
	named := n.recorded()
	paths := slices.DeleteFunc(slices.Clone(observed), func(path string) bool {
		return !slices.Contains(named, path) && acceptedBy(n.accepted, path) != ""
	})
	slices.Sort(paths)
	return slices.Compact(paths)
}

// recorded are the paths the entries name, sorted.
func (n retriedLeftovers) recorded() []string {
	recorded := []string{}
	for _, entry := range n.entries {
		recorded = append(recorded, entry.Paths...)
	}
	slices.Sort(recorded)
	return slices.Compact(recorded)
}

// unchecked says what an incomplete record leaves out because of accepted nodes,
// or nothing.
func (n retriedLeftovers) unchecked() string {
	names := writers(n.accepted)
	if !n.incomplete() || names == "" {
		return ""
	}
	return "files that accepted node " + names + " changed or was allowed to change are not checked for node " +
		n.nodeID + " unless the record names them"
}

// observedLeftovers groups the entries by node, sorted, with what Git showed.
func observedLeftovers(log []events.Event, facts Facts, retried []string) ([]retriedLeftovers, error) {
	entries, err := RetryLeftovers(log, facts.Definition, retried)
	if err != nil {
		return nil, err
	}
	byNode := map[string][]RetryLeftover{}
	for _, entry := range entries {
		byNode[entry.NodeID] = append(byNode[entry.NodeID], entry)
	}
	nodes := []retriedLeftovers{}
	accepted := map[string][]acceptedRun{}
	if len(byNode) > 0 {
		accepted = acceptedWrites(log, facts.Definition)
	}
	for _, id := range slices.Sorted(maps.Keys(byNode)) {
		state := facts.Leftovers[id]
		if !state.Observed {
			return nil, fmt.Errorf("%w: node %q", ErrLeftoversNotObserved, id)
		}
		nodes = append(nodes, retriedLeftovers{
			nodeID: id, entries: byNode[id], state: state, accepted: accepted[workspaceOf(facts.Definition.Nodes[id])],
		})
	}
	return nodes, nil
}

// baselineOf is the commit path was compared with: that of the entry naming it,
// else that of the first entry that widens to it.
func (n retriedLeftovers) baselineOf(path string) string {
	for _, entry := range n.entries {
		if slices.Contains(entry.Paths, path) {
			return entry.BaselineHead
		}
	}
	for _, entry := range n.entries {
		if entry.Widens(path) {
			return entry.BaselineHead
		}
	}
	return n.entries[0].BaselineHead
}

func (n retriedLeftovers) incomplete() bool {
	return slices.ContainsFunc(n.entries, func(e RetryLeftover) bool { return !e.Complete })
}

// maxNamedLeftovers bounds the paths a text names; Refusal.Paths holds all of
// them.
const maxNamedLeftovers = 20

// quotedPaths names untrusted paths, bounded.
func quotedPaths(paths []string) string {
	named := []string{}
	for _, path := range paths[:min(len(paths), maxNamedLeftovers)] {
		named = append(named, fmt.Sprintf("%q", path))
	}
	text := strings.Join(named, ", ")
	if rest := len(paths) - len(named); rest > 0 {
		text += fmt.Sprintf(" and %d more", rest)
	}
	return text
}

// restoreAdvice never puts a recorded name into a command line: a name is
// untrusted text that a shell could run.
const restoreAdvice = "To restore a path that the commit has, run `git --literal-pathspecs restore --source=<commit> --staged --worktree --ignore-skip-worktree-bits -- <path>`; " +
	"for one that it does not have, delete the file and run `git --literal-pathspecs rm --cached --sparse --ignore-unmatch -- <path>` " +
	"(an older Git has no --sparse: leave it out). " +
	"If a restored file still differs (Git LFS or another filter, or a line-ending conversion), write the committed bytes with `git show <commit>:<path> > <path>`. " +
	"Then repeat the command"

// pathGroups names the paths of each node, baseline commit and accepted writer:
// those that no accepted node run may have changed, and those it may have.
func pathGroups(paths []LeftoverPath, nodes []retriedLeftovers) (plain, held []string) {
	for _, node := range nodes {
		groups := map[[2]string][]string{}
		for _, path := range paths {
			if path.NodeID == node.nodeID {
				key := [2]string{path.AcceptedBy, node.baselineOf(path.Path)}
				groups[key] = append(groups[key], path.Path)
			}
		}
		for _, key := range slices.SortedFunc(maps.Keys(groups), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) }) {
			text := fmt.Sprintf("node %s, baseline commit %s: %s", node.nodeID, key[1], quotedPaths(groups[key]))
			if key[0] == "" {
				plain = append(plain, text)
			} else {
				held = append(held, text+" (may hold accepted work of node "+key[0]+")")
			}
		}
	}
	return plain, held
}

// heldAdvice gives no command: restoring these paths destroys accepted work.
const heldAdvice = "The baseline commit may not contain that accepted work, and it may itself already hold the forbidden change, " +
	"so look at both before you decide. The retry needs the commit's version, and restoring it loses what differs: " +
	"save a copy first and put the accepted content back once the run has ended"

func refuseScopeViolation(paths []LeftoverPath, nodes []retriedLeftovers) *Refusal {
	plain, held := pathGroups(paths, nodes)
	detail := "files that the interrupted node run changed outside the allowed paths still differ from the baseline commit"
	if len(plain) > 0 {
		detail += " (" + strings.Join(plain, "; ") + "). " + restoreAdvice
	}
	if len(held) > 0 {
		detail += ". Differing and not to be restored without a look: " + strings.Join(held, "; ") + ". " + heldAdvice
	}
	return &Refusal{Code: CodeScopeViolation, Paths: paths, Detail: detail + refusalNotes(nodes)}
}

// refusalNotes say what the paths of a refusal leave open.
func refusalNotes(nodes []retriedLeftovers) string {
	notes, committed, incomplete := "", []string{}, false
	for _, node := range nodes {
		committed = append(committed, node.checked(node.state.Committed)...)
		incomplete = incomplete || node.incomplete()
		if text := node.unchecked(); text != "" {
			notes += ". The record is incomplete, so " + text
		}
	}
	if len(committed) > 0 {
		notes += ". HEAD differs from the baseline commit too in " + quotedPaths(committed) + ": a commit holds that change, and restoring the files does not remove it"
	}
	if incomplete {
		notes += ". The record does not name every such path, so this lists every change outside the allowed paths that Git does not ignore, " +
			"and may include one of your own; ignored files that the record does not name are not checked"
	}
	return notes
}

// gone says in one sentence in how many of the restored paths accepted work may
// be lost, and whose, or nothing.
func (n retriedLeftovers) gone(restored []string) string {
	count, nodes := 0, map[string]bool{}
	for _, path := range restored {
		if by := acceptedBy(n.accepted, path); by != "" {
			count++
			for _, id := range strings.Split(by, ", ") {
				nodes[id] = true
			}
		}
	}
	if count == 0 {
		return ""
	}
	return fmt.Sprintf(" (accepted work of node %s may be gone in %d of these paths)",
		strings.Join(slices.Sorted(maps.Keys(nodes)), ", "), count)
}

// restoredText is what the warning says about one node.
func restoredText(node retriedLeftovers) string {
	recorded := node.recorded()
	names := quotedPaths(recorded)
	if names == "" {
		names = "no path could be named"
	}
	text := "node " + node.nodeID + ": " + names + node.gone(recorded)
	if committed := node.checked(node.state.Committed); len(committed) > 0 {
		text += " (HEAD still differs from the baseline commit in " + quotedPaths(committed) + ", so a commit holds that change)"
	}
	return text
}

// leftoverWarnings says what a retry that goes on cannot rule out: there is no
// content snapshot, and an incomplete record does not name every ignored file.
func leftoverWarnings(nodes []retriedLeftovers) []Warning {
	restored, incomplete, unchecked := []string{}, []string{}, ""
	for _, node := range nodes {
		restored = append(restored, restoredText(node))
		if node.incomplete() {
			incomplete = append(incomplete, node.nodeID)
		}
		if text := node.unchecked(); text != "" {
			unchecked += "; " + text
		}
	}
	warnings := []Warning{{
		Code: WarnLeftoversRestored, PIDs: []int{},
		Text: "what the interrupted run changed outside the allowed paths matches the baseline commit again (" + strings.Join(restored, "; ") +
			"); uncommitted changes of your own in these files that the run overwrote or deleted cannot be detected",
	}}
	if len(incomplete) > 0 {
		warnings = append(warnings, Warning{
			Code: WarnLeftoversIncomplete, PIDs: []int{},
			Text: "the record of node " + strings.Join(incomplete, ", ") + " does not name every path that was changed outside the allowed paths: " +
				"ignored files that it does not name were not checked" + unchecked,
		})
	}
	return warnings
}
