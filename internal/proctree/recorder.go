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

// Tracker is optionally implemented by a Recorder that wants to ask later
// whether the group of an announced process is empty.
type Tracker interface {
	// Track is called right after a successful start with Tree.Empty. The Tree
	// runs settle when its caller asks for it (Tree.Settle).
	Track(empty func() bool) (settle func())
}

// Keeper is optionally implemented by a Recorder that has to end a tree later,
// for example before the directory the process works in is deleted.
type Keeper interface {
	// Keep is called once after a successful start, also when Starting returned
	// nil, with the working directory of the command and its Tree. It may keep
	// the Tree but must not call it from Keep.
	Keep(directory string, tree *Tree)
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
	// settle is what a Tracker gave for this process; nil without one.
	settle func()
	// ending is set by the one caller that calls Ended. Not a sync.Once: that
	// would make every other caller wait for the recorder.
	ending atomic.Bool
}

// keep hands tree to a recorder that ends it later.
func keep(recorder Recorder, directory string, tree *Tree) {
	if keeper, ok := recorder.(Keeper); ok {
		keeper.Keep(directory, tree)
	}
}

func (r *recording) starting(recorder Recorder) {
	if recorder != nil {
		r.entry = recorder.Starting()
	}
}

// track hands the recorder the emptiness check of a process it was told about.
func (r *recording) track(recorder Recorder, empty func() bool) {
	if r.entry == nil {
		return
	}
	if tracker, ok := recorder.(Tracker); ok {
		r.settle = tracker.Track(empty)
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
