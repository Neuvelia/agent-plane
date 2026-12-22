package proctree

import "sync/atomic"

// Recorder is told about owned processes, so that a later runner can find those
// that outlived this one (ADR-0083). One Recorder may serve concurrent starts.
//
// Recording never decides whether a process runs: the methods return no error,
// because Tree would have nothing to do with one. An implementation keeps its
// own failures, must not block for long, and must not call back into the Tree.
//
// Start, Terminate and Empty call it on the caller's goroutine. Do not call them
// while holding a lock that the recorder takes.
type Recorder interface {
	// Starting is called right before the start. Nil means "not recorded".
	Starting() RecordEntry
}

// RecordEntry follows one process announced by Recorder.Starting.
type RecordEntry interface {
	// Started is called after the start and before the child is reaped, so the
	// identity is that of our child even if it has already exited. It is not
	// called when the identity cannot be read: the child runs on and the entry
	// stays unidentified.
	Started(Identity)
	// Ended is called at most once: when the start failed (no Started call
	// then), or when Terminate or Empty had proof that the group is empty.
	Ended()
}

// recording is the Tree's side of one RecordEntry; without an entry every
// method does nothing.
type recording struct {
	entry RecordEntry
	// ending is set by the one caller that calls Ended. Not a sync.Once: that
	// would make every other caller wait for the recorder.
	ending atomic.Bool
}

func (r *recording) starting(recorder Recorder) {
	if recorder != nil {
		r.entry = recorder.Starting()
	}
}

// started must run before anything can reap pid.
func (r *recording) started(pid int) {
	if r.entry == nil {
		return
	}
	// An unreadable identity is expressed by the missing Started call.
	if process, err := ReadProcess(pid); err == nil {
		r.entry.Started(process.Identity)
	}
}

func (r *recording) ended() {
	if r.entry != nil && r.ending.CompareAndSwap(false, true) {
		r.entry.Ended()
	}
}
