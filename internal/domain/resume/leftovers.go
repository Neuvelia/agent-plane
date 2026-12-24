package resume

import (
	"cmp"
	"errors"
	"fmt"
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
	// Complete is false when the caller has to look at every change outside
	// AllowedPaths too: this is the oldest abandoned node run of the node whose
	// record omitted or redacted paths.
	Complete bool
}

// LeftoverState is what Git shows of the leftovers of one node.
type LeftoverState struct {
	// Observed reports that Git was asked about every entry of the node. The
	// zero value is never "clean".
	Observed bool
	// Paths are those that still differ from the baseline commit.
	Paths []string
	// Committed are the looked-at paths that HEAD holds differently from the
	// baseline commit, so a commit keeps that change.
	Committed []string
}

// LeftoverPath is one path that still differs and the node that changed it.
type LeftoverPath struct {
	NodeID string
	Path   string
}

// ErrLeftoversNotObserved reports that Build was given no Git observation for a
// retried node that needs one. The caller reports why it could not observe.
var ErrLeftoversNotObserved = errors.New("resume: what an abandoned node run left in the workspace was not observed")

// RetryLeftovers lists what the caller has to look at in Git before Build: the
// abandoned node runs of the nodes in retry whose last recorded
// changed_files_scope check is red, sorted by node and node run. Each path is in
// one entry, that of the oldest such node run that covers it: it names the path,
// or its record is incomplete and the path is outside the scope. A later
// baseline can already hold the forbidden change (the node run committed it),
// while the oldest one is the state before any abandoned node run touched the
// path: an accepted retry had made it equal to that. The first incomplete entry
// of a node therefore takes the paths of every later one, which is then dropped.
// A warn-mode finding is green and needs no entry. An isolated node has none,
// because its worktree is discarded, and neither has a log that only lets the
// run finish (a failed node or a run cancel). Unknown names in retry are
// ignored: Build refuses them.
func RetryLeftovers(log []events.Event, definition *graph.Definition, retry []string) ([]RetryLeftover, error) {
	if len(log) == 0 || definition == nil {
		return nil, fmt.Errorf("%w: no events", ErrInconsistentLog)
	}
	if logEndsRun(log) {
		return []RetryLeftover{}, nil
	}
	entries := oldestPerPath(redChecks(log, sharedRetries(definition, retry)))
	slices.SortFunc(entries, func(a, b RetryLeftover) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.NodeRunID, b.NodeRunID))
	})
	return entries, nil
}

// oldestPerPath makes the entries of checks, which are ordered oldest first.
func oldestPerPath(checks []redCheck) []RetryLeftover {
	entries := []RetryLeftover{}
	named := map[nodePath]bool{}
	wide := map[string]int{} // by node ID, the index of its incomplete entry
	for _, check := range checks {
		entry := leftoverOf(check.key, check.payload)
		entry.Paths = slices.DeleteFunc(entry.Paths, func(path string) bool { return named[nodePath{entry.NodeID, path}] })
		for _, path := range entry.Paths {
			named[nodePath{entry.NodeID, path}] = true
		}
		if i, ok := wide[entry.NodeID]; ok {
			entries[i].Paths = append(entries[i].Paths, entry.Paths...)
			slices.Sort(entries[i].Paths)
			continue
		}
		if !entry.Complete {
			wide[entry.NodeID] = len(entries)
		} else if len(entry.Paths) == 0 {
			continue
		}
		entries = append(entries, entry)
	}
	return entries
}

type nodePath struct{ nodeID, path string }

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

// redCheck is the last scope check of one node run, when it is red.
type redCheck struct {
	key     nodeRunKey
	at      int // position in the log
	payload events.GateCheckPayload
}

// redChecks returns the red last scope checks of the node runs of nodes, oldest
// first: an earlier red one that a later attempt turned green counts no more.
func redChecks(log []events.Event, nodes map[string]bool) []redCheck {
	last := map[nodeRunKey]redCheck{}
	for at, e := range log {
		check, ok := e.Payload.(events.GateCheckPayload)
		if ok && check.Kind == events.CheckChangedFilesScope && nodes[e.NodeID] {
			key := nodeRunKey{e.NodeID, e.NodeRunID}
			last[key] = redCheck{key: key, at: at, payload: check}
		}
	}
	checks := []redCheck{}
	for _, check := range last {
		if check.payload.Verdict == events.CheckRed && check.payload.ChangedFiles != nil {
			checks = append(checks, check)
		}
	}
	slices.SortFunc(checks, func(a, b redCheck) int { return cmp.Compare(a.at, b.at) })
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
