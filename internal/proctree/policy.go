package proctree

import (
	"fmt"
	"time"
)

// DefaultGrace is the graceful-stop window used when Policy.Grace is zero.
const DefaultGrace = 5 * time.Second

// verifyBound limits how long Terminate waits for a forced tree to empty.
const verifyBound = time.Second

// Policy tunes one Terminate call. The zero value selects DefaultGrace and no
// second-interrupt channel.
type Policy struct {
	Grace    time.Duration   // zero selects DefaultGrace
	Escalate <-chan struct{} // closed on a second interrupt: skip the rest of the grace
}

func (p Policy) grace() time.Duration {
	if p.Grace <= 0 {
		return DefaultGrace
	}
	return p.Grace
}

// Method records how a tree ended: a graceful stop within the grace, a forced
// kill after it, or a tree that was already gone. On Linux "graceful" does not
// exclude a SIGKILL: it is sent before the grace is over when no live member is
// seen but forks cannot be ruled out, and it can cut short a cleanup whose steps
// each fork the next one and exit (ADR-0059, amendment for #412).
type Method string

// Method values reported by Terminate.
const (
	MethodGraceful      Method = "graceful"
	MethodForced        Method = "forced"
	MethodAlreadyExited Method = "already_exited"
)

// Outcome describes one Terminate call.
type Outcome struct {
	Method  Method
	Grace   time.Duration // configured
	Elapsed time.Duration // request to verified empty
	Leaked  int           // members counted after force, unreaped zombies included; at least 1 if the tree is not proven empty
	// LeaderEnded is true when the leader had ended before a signal of this
	// call reached the tree, so its exit status is its own; false means unknown. It says nothing
	// about the rest of the tree. Always false on Windows.
	LeaderEnded bool
}

// LeakError reports a tree that is not proven empty after force. The processes it
// counts may be alive, or zombies where the process table cannot be trusted.
type LeakError struct{ Leaked int }

func (e *LeakError) Error() string {
	return fmt.Sprintf("process tree not proven empty after forced termination: %d process(es) may be left", e.Leaked)
}
