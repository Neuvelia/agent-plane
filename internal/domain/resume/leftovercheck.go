package resume

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentplane/internal/domain/events"
)

// retriedLeftovers is what the record and Git say about one retried node.
type retriedLeftovers struct {
	nodeID  string
	entries []RetryLeftover
	state   LeftoverState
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
		for _, path := range slices.Compact(slices.Sorted(slices.Values(node.state.Paths))) {
			paths = append(paths, LeftoverPath{NodeID: node.nodeID, Path: path})
		}
	}
	if len(paths) > 0 {
		return nil, refuseScopeViolation(paths, nodes)
	}
	return leftoverWarnings(nodes), nil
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
	for _, id := range slices.Sorted(maps.Keys(byNode)) {
		state := facts.Leftovers[id]
		if !state.Observed {
			return nil, fmt.Errorf("%w: node %q", ErrLeftoversNotObserved, id)
		}
		nodes = append(nodes, retriedLeftovers{nodeID: id, entries: byNode[id], state: state})
	}
	return nodes, nil
}

// baselineOf is the commit path was compared with: that of the entry naming it,
// else that of the node's one entry that looks outside the scope.
func (n retriedLeftovers) baselineOf(path string) string {
	for _, entry := range n.entries {
		if slices.Contains(entry.Paths, path) {
			return entry.BaselineHead
		}
	}
	for _, entry := range n.entries {
		if !entry.Complete {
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
	"for one that it does not have, delete the file and run `git --literal-pathspecs rm --cached --sparse --ignore-unmatch -- <path>`. " +
	"If a restored file still differs (Git LFS or another filter, or a line-ending conversion), write the committed bytes with `git show <commit>:<path> > <path>`. " +
	"Then repeat the command"

func refuseScopeViolation(paths []LeftoverPath, nodes []retriedLeftovers) *Refusal {
	groups, committed, incomplete := []string{}, []string{}, false
	for _, node := range nodes {
		byCommit := map[string][]string{}
		for _, path := range paths {
			if path.NodeID == node.nodeID {
				head := node.baselineOf(path.Path)
				byCommit[head] = append(byCommit[head], path.Path)
			}
		}
		for _, head := range slices.Sorted(maps.Keys(byCommit)) {
			groups = append(groups, fmt.Sprintf("node %s, baseline commit %s: %s", node.nodeID, head, quotedPaths(byCommit[head])))
			incomplete = incomplete || node.incomplete()
		}
		committed = append(committed, node.state.Committed...)
	}
	detail := "files that the interrupted node run changed outside the allowed paths still differ from the baseline commit (" +
		strings.Join(groups, "; ") + "). " + restoreAdvice
	if len(committed) > 0 {
		detail += ". HEAD differs from the baseline commit too in " + quotedPaths(committed) + ": a commit holds that change, and restoring the files does not remove it"
	}
	if incomplete {
		detail += ". The record does not name every such path, so this lists every change outside the allowed paths that Git does not ignore, " +
			"and may include one of your own; ignored files that the record does not name are not checked"
	}
	return &Refusal{Code: CodeScopeViolation, Paths: paths, Detail: detail}
}

// leftoverWarnings says what a retry that goes on cannot rule out: there is no
// content snapshot, and an incomplete record does not name every ignored file.
func leftoverWarnings(nodes []retriedLeftovers) []Warning {
	restored, incomplete := []string{}, []string{}
	for _, node := range nodes {
		recorded := []string{}
		for _, entry := range node.entries {
			recorded = append(recorded, entry.Paths...)
		}
		slices.Sort(recorded)
		names := quotedPaths(slices.Compact(recorded))
		if names == "" {
			names = "no path could be named"
		}
		text := "node " + node.nodeID + ": " + names
		if len(node.state.Committed) > 0 {
			text += " (HEAD still differs from the baseline commit in " + quotedPaths(node.state.Committed) + ", so a commit holds that change)"
		}
		restored = append(restored, text)
		if node.incomplete() {
			incomplete = append(incomplete, node.nodeID)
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
				"ignored files that it does not name were not checked",
		})
	}
	return warnings
}
