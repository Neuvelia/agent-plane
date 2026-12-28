package main

import (
	"errors"
	"flag"
	"fmt"
	"time"
)

// runTimeoutFlag is the value of --run-timeout. Set rejects a non-positive
// value, so an explicit 0s is a usage error and not read as "unset" (zero limit
// means the flag was not given).
type runTimeoutFlag struct {
	limit time.Duration
}

func (f *runTimeoutFlag) String() string {
	if f == nil || f.limit <= 0 {
		return ""
	}
	return f.limit.String()
}

// Set parses and validates the duration (F3.4 Q5).
func (f *runTimeoutFlag) Set(value string) error {
	limit, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("--run-timeout: %w", err)
	}
	if limit <= 0 {
		return errors.New("--run-timeout must be greater than 0")
	}
	f.limit = limit
	return nil
}

// runTimeoutFlagOn registers --run-timeout on fs. The flag can only shorten the
// graph's limits.run_timeout_seconds, never extend it.
func runTimeoutFlagOn(fs *flag.FlagSet) *runTimeoutFlag {
	f := &runTimeoutFlag{}
	fs.Var(f, "run-timeout", "cancel the run after duration `D` (for example 10m); it can only shorten the graph's limits.run_timeout_seconds, a longer value has no effect")
	return f
}

// parseRunTermination is parseTermination plus the --run-timeout cap.
func parseRunTermination(grace time.Duration, runTimeout *runTimeoutFlag, escalate <-chan struct{}) (termination, error) {
	term, err := parseTermination(grace, escalate)
	term.runTimeout = runTimeout.limit
	return term, err
}
