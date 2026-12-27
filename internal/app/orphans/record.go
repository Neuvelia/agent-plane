// Package orphans classifies what an owned-process record says against the
// processes of this machine (ADR-0083 decision 3). It only reads facts: it
// signals nothing and changes nothing.
package orphans

import "errors"

// ErrNoProcess reports that a process provably does not exist. Every other
// error of a ProcessTable means "cannot be read", never "gone".
var ErrNoProcess = errors.New("no such process")

// Host says where process ids and start times are comparable.
type Host struct {
	BootID string
	// PIDNamespace is 0 where the platform has none.
	PIDNamespace uint64
}

// Identity names one process of a Host: a pid is reused, a pid with its start
// time is not.
type Identity struct {
	PID   int
	Start uint64
}

// Process is one observed process, a zombie nobody has reaped included.
type Process struct {
	Identity
	Group int
	// Live is false only when no thread can run any more (ADR-0059).
	Live bool
}

// Kind says what a recorded process was started for.
type Kind string

// Segment is what one runner recorded about one execution of a run.
type Segment struct {
	// Runner is nil when its line is missing or malformed.
	Runner  *Runner
	Entries []Entry
	// Complete is false when processes may exist that the record does not list.
	Complete bool
	// Closed means the runner was done with the run.
	Closed bool
}

// Runner is the recorded runner of a segment.
type Runner struct {
	Version int
	PID     int
	// Host and StartTime are nil when the runner could not read them.
	Host      *Host
	StartTime *uint64
}

// Group is the listing of one process group.
type Group struct {
	Members []Process
	// Err says that the group cannot be read.
	Err error
}

// Entry is one recorded process.
type Entry struct {
	Number uint64
	Kind   Kind
	NodeID string
	// Identity is nil when the process may have been started but was not
	// identified.
	Identity *Identity
	// Settled means the record already says the process is over: ended, or
	// resolved with any outcome but leaked. Such an entry is not classified.
	Settled bool
}
