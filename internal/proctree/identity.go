package proctree

import "errors"

// ErrNoProcess reports that a process provably does not exist. Every other
// error of ReadProcess means "cannot be read", never "gone".
var ErrNoProcess = errors.New("proctree: no such process")

// Host says where process ids and start times are comparable: two readings
// describe the same process table only if their Hosts are equal (ADR-0083
// decision 3).
type Host struct {
	// BootID identifies one boot of the machine.
	BootID string
	// PIDNamespace is the inode of the pid namespace on Linux and 0 on macOS,
	// which has none.
	PIDNamespace uint64
}

// Identity names one process of a Host. A pid is reused; a pid with its start
// time is not.
type Identity struct {
	PID int
	// Start is comparable only within one Host: clock ticks since boot on
	// Linux, microseconds since the epoch on macOS.
	Start uint64
}

// Process is one observed process, a zombie that nobody has reaped included.
type Process struct {
	Identity
	Group int // process group id
	// Live is false only when no thread can run any more (ADR-0059).
	Live bool
}

// Group is the answer about one process group: what GroupMembers returns for it.
type Group struct {
	Members []Process
	Err     error
}
