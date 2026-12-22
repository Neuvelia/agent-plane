package store

import (
	"os"
	"path/filepath"
)

// closeProcesses ends the record when the run ends in this process: it removes
// the file if nothing may be left and appends `closed` otherwise. It needs the
// run lock for that, so it takes it again if a failed log released it. It cannot
// fail the run.
func (w *Writer) closeProcesses() {
	r := w.processes
	if r == nil {
		return
	}
	nothingLeft := r.seal()
	if r.file == nil {
		return
	}
	defer func() {
		_ = r.file.Close() // every line went out with its own write
		r.file = nil       // a second Close of the writer does nothing
	}()
	if !r.ownsPath() {
		r.warn(r.noticeOnce("could not be closed: the file was moved or replaced"))
		return
	}
	if w.lock.held() {
		r.finish(nothingLeft)
		return
	}
	lock, err := reacquireRunLock(filepath.Join(w.runDir, lockFile), r.ops.relock)
	if err != nil {
		return // the record stays incomplete, as the log failure already printed
	}
	defer func() { _ = lock.release() }() // closing the descriptor unlocks too
	if r.ownsPath() && r.unchanged() {
		r.finish(nothingLeft)
	}
}

// seal asks every group that was not seen empty once more, then makes the record
// ignore all later calls; from then on only the caller touches the file. The
// answer is what the entries were told, not what the checks return: a check can
// be true while the Ended call of another goroutine is still on its way.
func (r *ProcessRecord) seal() (nothingLeft bool) {
	for _, group := range r.trackedGroups() {
		group.empty()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sealed = true
	r.tracked = nil
	return r.open == 0
}

func (r *ProcessRecord) trackedGroups() []*trackedGroup {
	r.mu.Lock()
	defer r.mu.Unlock()
	groups := make([]*trackedGroup, 0, len(r.tracked))
	for group := range r.tracked {
		groups = append(groups, group)
	}
	return groups
}

// finish needs a sealed record and the run lock.
func (r *ProcessRecord) finish(nothingLeft bool) {
	if nothingLeft && r.ops.remove(r.path) == nil {
		return
	}
	r.mark()
	if r.unmarked || !r.begun {
		// Without the incomplete line the record would look complete; without the
		// runner line, closed would be read as the end of the runner before it.
		return
	}
	if err := r.write(processLine{Type: closedLine}, maxProcessRecordBytes); err != nil {
		r.warn(r.noticeOnce("could not be closed" + causeText(err)))
	}
}

// ownsPath reports whether the path still names the file this record created. It
// is false if the run directory was never published, was removed, or holds
// something else, a symlink included.
func (r *ProcessRecord) ownsPath() bool {
	named, err := os.Lstat(r.path)
	if err != nil {
		return false
	}
	created, err := r.file.Stat()
	return err == nil && os.SameFile(named, created)
}

// unchanged reports whether the file holds only this record's own bytes. While
// the lock was free another runner may have started a segment, and a closed line
// would then be read as that runner's.
func (r *ProcessRecord) unchanged() bool {
	info, err := r.file.Stat()
	return err == nil && info.Size() == r.size
}
