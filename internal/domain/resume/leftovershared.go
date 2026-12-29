package resume

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// Nodes that are not isolated and have the same directory write into one
// workspace and share its HEAD. Only that directory, cleaned, is compared: a
// node that reaches the workspace by another path, or a Shell node without a
// cwd, is not seen to share it.

func isShared(node graph.NodeDefinition) bool { return node.Config["isolation"] != "worktree" }

// workspaceOf is the directory a node writes into: an Agent's workspace, a
// Shell node's cwd.
func workspaceOf(node graph.NodeDefinition) string {
	for _, key := range []string{"workspace", "cwd"} {
		if dir, ok := node.Config[key].(string); ok && dir != "" {
			return filepath.Clean(dir)
		}
	}
	return ""
}

func sharingNodes(definition *graph.Definition, workspace string) map[string]bool {
	nodes := map[string]bool{}
	for id, node := range definition.Nodes {
		if isShared(node) && workspaceOf(node) == workspace {
			nodes[id] = true
		}
	}
	return nodes
}

// acceptedRun is what is known of the writes of an accepted node run: the paths
// its evidence and its last scope check name, and those its node is allowed to
// change. A warn-mode check is green although it names files outside the scope. A node run with
// neither, such as a Shell node without a scope, cannot be attributed anything.
type acceptedRun struct {
	nodeID  string
	at      int // position of its acceptance in the log
	named   map[string]bool
	allowed []string
}

func (r acceptedRun) mayHaveChanged(path string) bool {
	return r.named[path] || allows(r.allowed, path)
}

// acceptedWrites returns the accepted node runs of every shared workspace, in
// log order.
func acceptedWrites(log []events.Event, definition *graph.Definition) map[string][]acceptedRun {
	written := writtenPaths{evidence: map[events.NodeRunID][]string{}, checked: map[events.NodeRunID][]string{}}
	accepted := map[string][]acceptedRun{}
	for at, e := range log {
		written.add(e)
		finished, ok := e.Payload.(events.NodeFinishedPayload)
		node, known := definition.Nodes[e.NodeID]
		if ok && known && isShared(node) && finished.Status == string(run.NodeSucceeded) {
			workspace := workspaceOf(node)
			accepted[workspace] = append(accepted[workspace],
				acceptedRun{nodeID: e.NodeID, at: at, named: written.of(e.NodeRunID), allowed: allowedOf(node)})
		}
	}
	return accepted
}

// writtenPaths are what the log names as written, by node run: by its evidence,
// all of it, and by its last scope check.
type writtenPaths struct {
	evidence, checked map[events.NodeRunID][]string
}

func (w writtenPaths) add(e events.Event) {
	switch p := e.Payload.(type) {
	case events.NodeEvidencePayload:
		for _, file := range p.ChangedFiles {
			w.evidence[e.NodeRunID] = append(w.evidence[e.NodeRunID], file.Path)
		}
	case events.GateCheckPayload:
		if p.Kind == events.CheckChangedFilesScope {
			w.checked[e.NodeRunID], _ = p.EvidencePaths()
		}
	}
}

func (w writtenPaths) of(id events.NodeRunID) map[string]bool {
	named := map[string]bool{}
	for _, path := range slices.Concat(w.evidence[id], w.checked[id]) {
		named[path] = true
	}
	return named
}

// allowedOf is the scope a node declares, for itself or for its Gate.
func allowedOf(node graph.NodeDefinition) []string {
	configs := []graph.NodeConfig{node.Config}
	if node.Loop != nil {
		configs = append(configs, node.Loop.Gate.Config)
	}
	allowed := []string{}
	for _, config := range configs {
		switch list := config["allowed_paths"].(type) {
		case []string:
			allowed = append(allowed, list...)
		case []any:
			for _, item := range list {
				if rule, ok := item.(string); ok {
					allowed = append(allowed, rule)
				}
			}
		}
	}
	return allowed
}

// allows reports that a rule covers path. A rule that cannot be read, as after
// redaction, covers nothing.
func allows(rules []string, path string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool {
		normalized, err := scope.Normalize([]string{rule})
		return err == nil && scope.Rules(normalized).Allows(path)
	})
}

// covers reports that the check of entry says something about path.
func covers(entry RetryLeftover, path string) bool {
	return slices.Contains(entry.Paths, path) || entry.Widens(path)
}

// Widens reports that Git has to be asked about path for this entry although the
// entry may not name it.
func (l RetryLeftover) Widens(path string) bool {
	return !l.Complete && !allows(l.AllowedPaths, path)
}

// lastAccepted is the position of the last accepted node run that may have
// changed path, or -1.
func lastAccepted(accepted []acceptedRun, path string) int {
	at := -1
	for _, r := range accepted {
		if r.mayHaveChanged(path) {
			at = r.at
		}
	}
	return at
}

// acceptedBy names the accepted nodes that may have changed path, sorted.
func acceptedBy(accepted []acceptedRun, path string) string {
	nodes := map[string]bool{}
	for _, r := range accepted {
		if r.mayHaveChanged(path) {
			nodes[r.nodeID] = true
		}
	}
	return strings.Join(slices.Sorted(maps.Keys(nodes)), ", ")
}

// writers names the accepted nodes that anything can be attributed to, sorted.
func writers(accepted []acceptedRun) string {
	nodes := map[string]bool{}
	for _, r := range accepted {
		if len(r.named) > 0 || len(r.allowed) > 0 {
			nodes[r.nodeID] = true
		}
	}
	return strings.Join(slices.Sorted(maps.Keys(nodes)), ", ")
}
