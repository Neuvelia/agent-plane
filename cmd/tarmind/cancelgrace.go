package main

import (
	"flag"
	"fmt"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// maxCancelGrace bounds --cancel-grace: a longer grace is a typing mistake, not
// a wish to wait that long for a child that was asked to stop.
const maxCancelGrace = 10 * time.Minute

// cancelGraceFlag registers --cancel-grace on fs; the default is proctree's
// (5 s, F3.4 Q2).
func cancelGraceFlag(fs *flag.FlagSet) *time.Duration {
	return fs.Duration("cancel-grace", proctree.DefaultGrace, "give a cancelled process tree the time `D` to exit on its own before it is killed (Unix; for example 5s)")
}

// validateCancelGrace rejects a non-positive or absurd grace.
func validateCancelGrace(grace time.Duration) error {
	if grace <= 0 || grace > maxCancelGrace {
		return fmt.Errorf("--cancel-grace must be greater than 0 and at most %s", maxCancelGrace)
	}
	return nil
}

// termination is what a command hands every executor and adapter: the grace
// and the second-interrupt channel of its context (F3.4 task 2).
type termination struct {
	grace    time.Duration
	escalate <-chan struct{}
	// runTimeout is the --run-timeout cap (run only); zero means none.
	runTimeout time.Duration
}

func (t termination) policy() proctree.Policy {
	return proctree.Policy{Grace: t.grace, Escalate: t.escalate}
}

// limits sets the scheduler's abandon bound to the grace plus the margin that
// covers the forced kill, so a process tree is killed before its executor is
// abandoned. It also carries the --run-timeout cap, which only shortens the
// graph's run limit.
func (t termination) limits() runtime.TimeLimits {
	return runtime.TimeLimits{AbandonBound: runtime.AbandonBoundFor(t.grace), RunTimeoutCap: t.runTimeout}
}

// drainBound is how long serve waits for cancelled runs on shutdown: the
// abandon bound, which already exceeds the grace, plus a second to record the
// terminal events.
func (t termination) drainBound() time.Duration {
	return runtime.AbandonBoundFor(t.grace) + time.Second
}

// parseTermination validates grace and binds it to the escalation channel of
// the command's context.
func parseTermination(grace time.Duration, escalate <-chan struct{}) (termination, error) {
	if err := validateCancelGrace(grace); err != nil {
		return termination{}, err
	}
	return termination{grace: grace, escalate: escalate}, nil
}
