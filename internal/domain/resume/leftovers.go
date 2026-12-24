package resume

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
)

// A retried node run starts with a new baseline, so what an abandoned one wrote
// outside its scope would be in no check of the new run (F3.3-Q14).

// RetryLeftover is what the caller has to look at in Git for one abandoned node
// run of a node that --retry names: its last recorded changed_files_scope check,
// which was red.
type RetryLeftover struct {
	NodeID    string
	NodeRunID events.NodeRunID
	// BaselineHead is the commit the paths are compared with.
	BaselineHead string
	// Paths are the recorded paths outside the scope, sorted; never nil.
	Paths []string
	// AllowedPaths is the recorded scope of the check.
	AllowedPaths []string
	// Complete is false when paths were omitted or redacted, so that Paths does
	// not name all of them.
	Complete bool
}

// LeftoverState is what Git shows of the leftovers of one node.
type LeftoverState struct {
	// Observed reports that Git was asked about every entry of the node. The
	// zero value is never "clean".
	Observed bool
	// Paths are those that still differ from the baseline commit.
	Paths []string
}

// LeftoverPath is one path that still differs and the node that changed it.
type LeftoverPath struct {
	NodeID string
	Path   string
}

// ErrLeftoversNotObserved reports that Build was given no Git observation for a
// retried node that needs one. The caller reports why it could not observe.
var ErrLeftoversNotObserved = errors.New("resume: what an abandoned node run left in the workspace was not observed")

// RetryLeftovers lists what the caller has to look at in Git before Build: one
// entry per node in retry and abandoned node run whose last recorded
// changed_files_scope check is red, sorted by node and node run. A warn-mode
// finding is green and needs no entry. An isolated node has none, because its
// worktree is discarded, and neither has a log that only lets the run finish (a
// failed node or a run cancel). Unknown names in retry are ignored: Build
// refuses them.
func RetryLeftovers(log []events.Event, definition *graph.Definition, retry []string) ([]RetryLeftover, error) {
	if len(log) == 0 || definition == nil {
		return nil, fmt.Errorf("%w: no events", ErrInconsistentLog)
	}
	entries := []RetryLeftover{}
	if logEndsRun(log) {
		return entries, nil
	}
	for key, check := range lastScopeChecks(log, sharedRetries(definition, retry)) {
		if check.Verdict == events.CheckRed && check.ChangedFiles != nil {
			entries = append(entries, leftoverOf(key, check))
		}
	}
	slices.SortFunc(entries, func(a, b RetryLeftover) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.NodeRunID, b.NodeRunID))
	})
	return entries, nil
}

// logEndsRun reports that the recorded events alone make a resume only finish
// the run.
func logEndsRun(log []events.Event) bool {
	for _, e := range log {
		switch p := e.Payload.(type) {
		case events.CancelRequestedPayload:
			if e.NodeID == "" && p.Scope == events.CancelScopeRun {
				return true
			}
		case events.NodeFinishedPayload:
			if p.Status == string(run.NodeFailed) {
				return true
			}
		case events.NodeTerminatedPayload:
			if p.Status == string(run.NodeFailed) {
				return true
			}
		}
	}
	return false
}

// sharedRetries are the retried nodes that write into the shared workspace.
func sharedRetries(definition *graph.Definition, retry []string) map[string]bool {
	nodes := map[string]bool{}
	for _, id := range retry {
		if node, ok := definition.Nodes[id]; ok && node.Config["isolation"] != "worktree" {
			nodes[id] = true
		}
	}
	return nodes
}

type nodeRunKey struct {
	nodeID    string
	nodeRunID events.NodeRunID
}

// lastScopeChecks maps every node run of nodes to its last scope check: an
// earlier red one that a later attempt turned green counts no more.
func lastScopeChecks(log []events.Event, nodes map[string]bool) map[nodeRunKey]events.GateCheckPayload {
	checks := map[nodeRunKey]events.GateCheckPayload{}
	for _, e := range log {
		check, ok := e.Payload.(events.GateCheckPayload)
		if ok && check.Kind == events.CheckChangedFilesScope && nodes[e.NodeID] {
			checks[nodeRunKey{e.NodeID, e.NodeRunID}] = check
		}
	}
	return checks
}

func leftoverOf(key nodeRunKey, check events.GateCheckPayload) RetryLeftover {
	recorded, omitted := check.EvidencePaths()
	paths := slices.DeleteFunc(slices.Clone(recorded), looksRedacted)
	slices.Sort(paths)
	return RetryLeftover{
		NodeID: key.nodeID, NodeRunID: key.nodeRunID, BaselineHead: check.ChangedFiles.BaselineHead,
		Paths: slices.Compact(paths), AllowedPaths: slices.Clone(check.ChangedFiles.AllowedPaths),
		Complete: !omitted && !check.ChangedFiles.ScopeRedacted && len(paths) == len(recorded),
	}
}

// looksRedacted reports the marker of the run's redactor: one byte three times,
// punctuation chosen to be in no secret. A real path with such a run of bytes is
// taken for redacted too, which only makes the observation wider.
func looksRedacted(path string) bool {
	for i := 2; i < len(path); i++ {
		if b := path[i]; path[i-1] == b && path[i-2] == b && !isPlainPathByte(b) {
			return true
		}
	}
	return false
}

func isPlainPathByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("._-/ ", b) >= 0
}

// checkLeftovers refuses a retry while what an abandoned node run changed
// outside its scope still differs from its baseline.
func checkLeftovers(log []events.Event, facts Facts, retried []string) error {
	entries, err := RetryLeftovers(log, facts.Definition, retried)
	if err != nil {
		return err
	}
	baselines, incomplete := map[string][]string{}, false
	for _, entry := range entries {
		baselines[entry.NodeID] = append(baselines[entry.NodeID], entry.BaselineHead)
		incomplete = incomplete || !entry.Complete
	}
	paths := []LeftoverPath{}
	for _, id := range slices.Sorted(maps.Keys(baselines)) {
		state := facts.Leftovers[id]
		if !state.Observed {
			return fmt.Errorf("%w: node %q", ErrLeftoversNotObserved, id)
		}
		for _, path := range slices.Compact(slices.Sorted(slices.Values(state.Paths))) {
			paths = append(paths, LeftoverPath{NodeID: id, Path: path})
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return refuseScopeViolation(paths, baselines, incomplete)
}

// maxNamedLeftovers bounds the paths a refusal text names; Refusal.Paths holds
// all of them.
const maxNamedLeftovers = 20

func refuseScopeViolation(paths []LeftoverPath, baselines map[string][]string, incomplete bool) *Refusal {
	named := []string{}
	for _, path := range paths[:min(len(paths), maxNamedLeftovers)] {
		named = append(named, fmt.Sprintf("%s: %q", path.NodeID, path.Path))
	}
	if rest := len(paths) - len(named); rest > 0 {
		named = append(named, fmt.Sprintf("and %d more", rest))
	}
	commits := []string{}
	for _, id := range slices.Sorted(maps.Keys(baselines)) {
		if slices.ContainsFunc(paths, func(p LeftoverPath) bool { return p.NodeID == id }) {
			heads := slices.Compact(slices.Sorted(slices.Values(baselines[id])))
			commits = append(commits, fmt.Sprintf("%s of node %s", strings.Join(heads, " or "), id))
		}
	}
	detail := "files were changed outside the allowed paths by the interrupted node run and still differ: " + strings.Join(named, ", ") +
		"; restore them to the baseline commit (" + strings.Join(commits, ", ") + "), then repeat the command"
	if incomplete {
		detail += ". The record does not name every such path, so this lists every change outside the allowed paths and may include one of your own"
	}
	return &Refusal{Code: CodeScopeViolation, Paths: paths, Detail: detail}
}
