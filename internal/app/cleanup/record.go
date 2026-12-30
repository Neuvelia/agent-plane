// Package cleanup decides which worktrees and refs that runs left behind may be
// removed (F3.1, ADR-0095). It reads the facts it is given and touches nothing:
// ownership comes from a run's log, content and refs from the caller.
package cleanup

import "github.com/Neuvelia/tarmind/internal/domain/events"

// Record is what the log of one run says about its isolation. Every text of it
// is untrusted.
type Record struct {
	// SourceRoot and BaseSHA are empty when the log records no worktree.
	SourceRoot, BaseSHA string
	// NodeRuns maps a node run ID to what the log records of it.
	NodeRuns map[string]NodeRun
	// NodeIDs holds every node the log names.
	NodeIDs map[string]bool
	// UnitCommits holds, by node ID, every commit recorded for its unit ref.
	UnitCommits map[string]map[string]bool
	// IntegratedCommits holds every recorded integration tip. A resume can move
	// the ref back to an earlier one.
	IntegratedCommits map[string]bool
	// ViewCommits holds, by node ID, every view commit recorded (F3.1b).
	ViewCommits map[string]map[string]bool
	// Paths lists the recorded worktree directories.
	Paths []string
}

// NodeRun is one node run of a log.
type NodeRun struct {
	NodeID string
	// Path is the recorded worktree directory, empty when none was recorded.
	Path string
	// Integrated is the unit commit that was merged for this node run.
	Integrated string
	// View is the view commit its worktree was checked out at; empty when it
	// started from the base commit.
	View string
}

// RecordOf reads the record of a log.
func RecordOf(log []events.Event) Record {
	r := Record{NodeRuns: map[string]NodeRun{}, NodeIDs: map[string]bool{}, UnitCommits: map[string]map[string]bool{}, IntegratedCommits: map[string]bool{}, ViewCommits: map[string]map[string]bool{}}
	for _, e := range log {
		if e.NodeID != "" {
			r.NodeIDs[e.NodeID] = true
		}
		if e.NodeRunID != "" {
			n := r.NodeRuns[string(e.NodeRunID)]
			n.NodeID = e.NodeID
			r.NodeRuns[string(e.NodeRunID)] = n
		}
		r.observe(e)
	}
	return r
}

func (r *Record) observe(e events.Event) {
	switch p := e.Payload.(type) {
	case events.WorkspacePreparedPayload:
		r.SourceRoot, r.BaseSHA = p.SourceRoot, p.BaseSHA
		r.Paths = append(r.Paths, p.Path)
		n := r.NodeRuns[string(e.NodeRunID)]
		n.Path, n.View = p.Path, p.ViewCommit
		if p.ViewCommit != "" {
			record(r.ViewCommits, e.NodeID, p.ViewCommit)
		}
		r.NodeRuns[string(e.NodeRunID)] = n
	case events.WorkspaceIntegratedPayload:
		record(r.UnitCommits, e.NodeID, p.UnitCommit)
		r.IntegratedCommits[p.IntegratedCommit] = true
		n := r.NodeRuns[string(e.NodeRunID)]
		n.Integrated = p.UnitCommit
		r.NodeRuns[string(e.NodeRunID)] = n
	case events.WorkspaceConflictPayload:
		// The conflict of a view names the unit of another node.
		if p.Stage == "" {
			record(r.UnitCommits, e.NodeID, p.UnitCommit)
		}
	}
}

func record(commits map[string]map[string]bool, nodeID, commit string) {
	if commits[nodeID] == nil {
		commits[nodeID] = map[string]bool{}
	}
	commits[nodeID][commit] = true
}
