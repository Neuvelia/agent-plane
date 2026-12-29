package resume

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// A retried node run starts with a new baseline, so what an abandoned one wrote
// outside its scope would be in no check of the new run (F3.3-Q14).

// RetryLeftover is what the caller has to look at in Git with one baseline for a
// node that --retry names.
type RetryLeftover struct {
	// NodeID is the retried node.
	NodeID string
	// NodeRunID is the abandoned node run whose check gives the baseline; it can
	// be one of another node that shares the workspace.
	NodeRunID events.NodeRunID
	// BaselineHead is the commit the paths are compared with.
	BaselineHead string
	// Paths are the recorded paths compared with this baseline, sorted; never nil.
	Paths []string
	// AllowedPaths bounds the widening, and is read only when Complete is false.
	AllowedPaths []string
	// Complete is false when the caller has to look at every change outside
	// AllowedPaths too, except what an earlier entry of the node looks at that
	// way: the record of the check omitted or redacted paths.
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
	// AcceptedBy names the accepted nodes, comma separated, that changed or
	// were allowed to change the path; empty when there is none.
	AcceptedBy string
}

// ErrLeftoversNotObserved reports that Build was given no Git observation for a
// retried node that needs one. The caller reports why it could not observe.
var ErrLeftoversNotObserved = errors.New("resume: what an abandoned node run left in the workspace was not observed")

// RetryLeftovers lists what the caller has to look at in Git before Build for
// the nodes in retry, by node and, within a node, oldest check first. A node has
// entries only for the paths that its own red changed_files_scope checks cover:
// they name the path, or their record is incomplete and the path is outside the
// scope. Nodes that share a workspace share HEAD, so each such path is compared
// with the baseline of the oldest abandoned node run of any of them whose last
// check is red and covers it. A later baseline can already hold the forbidden
// change (a node run committed it), while the oldest is the state before any
// recorded out-of-scope change of the path. A check of a node that is not
// retried is too old for a path that a node run accepted after it may have
// changed; the checks of every retried node count, so two of them never compare
// one path with different commits. A warn-mode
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
	accepted := acceptedWrites(log, definition)
	retried := sharedRetries(definition, retry)
	for _, id := range slices.Sorted(maps.Keys(retried)) {
		workspace := workspaceOf(definition.Nodes[id])
		checks := redChecks(log, sharingNodes(definition, workspace))
		entries = append(entries, entriesOf(id, retried, checks, accepted[workspace])...)
	}
	return entries, nil
}

// entriesOf makes the entries of the retried node from the red checks of its
// workspace, which are ordered oldest first. retried holds every retried node.
func entriesOf(nodeID string, retried map[string]bool, checks []redCheck, accepted []acceptedRun) []RetryLeftover {
	found := make([]RetryLeftover, len(checks))
	for i, check := range checks {
		found[i] = leftoverOf(check.key, check.payload)
	}
	// own is the node's first incomplete check, or -1.
	own := slices.IndexFunc(found, func(e RetryLeftover) bool { return e.NodeID == nodeID && !e.Complete })
	assigned := workspaceChecks{checks: checks, found: found, retried: retried, accepted: accepted}.assignPaths(nodeID, own)
	entries := []RetryLeftover{}
	for i, entry := range found {
		widens := !entry.Complete && own >= 0 && i <= own
		if len(assigned[i]) == 0 && !widens {
			continue
		}
		if widens {
			// Outside its own scope and that of the retried node.
			entry.AllowedPaths = slices.Concat(entry.AllowedPaths, found[own].AllowedPaths)
		}
		entry.NodeID, entry.Paths, entry.Complete = nodeID, assigned[i], !widens
		if entry.Paths == nil {
			entry.Paths = []string{}
		}
		slices.Sort(entry.Paths)
		entries = append(entries, entry)
	}
	return entries
}

// workspaceChecks are the red checks of one workspace, oldest first, with what
// decides which of them gives the baseline of a path.
type workspaceChecks struct {
	checks []redCheck
	found  []RetryLeftover // the entry of each check, by the same index
	// retried holds every retried node.
	retried  map[string]bool
	accepted []acceptedRun
}

// assignPaths gives every path that the checks of nodeID cover to the oldest
// check that can give its baseline, by the index of that check. own is the
// node's first incomplete check, or -1.
func (w workspaceChecks) assignPaths(nodeID string, own int) map[int][]string {
	paths := map[string]bool{}
	for _, entry := range w.found {
		for _, path := range entry.Paths {
			if entry.NodeID == nodeID || own >= 0 && !allows(w.found[own].AllowedPaths, path) {
				paths[path] = true
			}
		}
	}
	assigned := map[int][]string{}
	for path := range paths {
		i := w.baselineCheck(path)
		assigned[i] = append(assigned[i], path)
	}
	return assigned
}

// baselineCheck is the index of the oldest check that covers path and is one of
// a retried node's or newer than the last accepted node run that may have changed
// the path. One of the node's own covers the path.
func (w workspaceChecks) baselineCheck(path string) int {
	since := lastAccepted(w.accepted, path)
	for i, entry := range w.found {
		if covers(entry, path) && (w.retried[entry.NodeID] || w.checks[i].at > since) {
			return i
		}
	}
	return 0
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
