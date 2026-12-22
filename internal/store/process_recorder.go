package store

import "agentplane/internal/proctree"

// ProcessRecorder records the processes one node starts for one purpose.
type ProcessRecorder struct {
	record *ProcessRecord
	kind   ProcessKind
	nodeID string
}

var _ proctree.Recorder = (*ProcessRecorder)(nil)

// Recorder returns the recorder to pass to proctree.StartRecorded for processes
// of kind that nodeID starts. It is never nil, whatever the record is.
func (r *ProcessRecord) Recorder(kind ProcessKind, nodeID string) *ProcessRecorder {
	return &ProcessRecorder{record: r, kind: kind, nodeID: nodeID}
}

// Starting implements proctree.Recorder.
func (p *ProcessRecorder) Starting() proctree.RecordEntry {
	r := p.record
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.sealed {
		r.mu.Unlock()
		return nil
	}
	r.entries++
	r.open++
	entry := &processEntry{record: r, number: r.entries}
	notice := r.add(processLine{Type: startingLine, Entry: entry.number, Kind: p.kind, NodeID: p.nodeID})
	r.mu.Unlock()
	r.warn(notice)
	return entry
}

type trackedGroup struct{ empty func() bool }

// Track hands the record the check of one started process, Tree.Empty: the
// record cannot reach the Tree itself, and has to ask once more when the run
// ends. Call it right after the start, and call settle after Wait and after every
// termination. settle checks once; when the group is empty the record forgets the
// check, and with it the Tree. Neither may be called while holding a lock that
// Ended needs.
func (p *ProcessRecorder) Track(empty func() bool) (settle func()) {
	r := p.record
	if r == nil {
		return func() {}
	}
	group := &trackedGroup{empty: empty}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return func() {}
	}
	r.tracked[group] = struct{}{}
	return func() {
		if !empty() {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.tracked, group)
	}
}

// processEntry follows one process. It counts even when its lines are no longer
// written, because the end of the run needs to know whether something is left.
type processEntry struct {
	record *ProcessRecord
	number uint64
	ended  bool // guarded by record.mu
}

// Started implements proctree.RecordEntry.
func (e *processEntry) Started(identity proctree.Identity) {
	start := identity.Start
	e.report(processLine{Type: startedLine, Entry: e.number, PID: identity.PID, StartTime: &start})
}

// Ended implements proctree.RecordEntry.
func (e *processEntry) Ended() { e.report(processLine{Type: endedLine, Entry: e.number}) }

func (e *processEntry) report(line processLine) {
	r := e.record
	r.mu.Lock()
	if r.sealed || e.ended {
		r.mu.Unlock()
		return
	}
	if line.Type == endedLine {
		e.ended = true
		r.open--
	}
	notice := r.add(line)
	r.mu.Unlock()
	r.warn(notice)
}
