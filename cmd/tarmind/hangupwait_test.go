package main

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// recordedWaits is a hangupWait whose waits end at once and are noted. arrive is
// called at the start of the wait with that number, before its time is over.
func recordedWaits(terminals []func() bool, waited *[]time.Duration, arrive func(number int) bool) hangupWait {
	return hangupWait{terminals: terminals, after: func(wait time.Duration) <-chan time.Time {
		*waited = append(*waited, wait)
		if arrive != nil && arrive(len(*waited)) {
			return nil // only the cancellation ends this wait
		}
		over := make(chan time.Time)
		close(over)
		return over
	}}
}

// A stream that ended gets hangupGrace; one that was a terminal and is none any
// more gets goneTerminalGrace in all (ADR-0091 decision 8).
//
// roadmap: F3.4-AC2
func TestHangupWaitDependsOnTheTerminal(t *testing.T) {
	gone, there := func() bool { return false }, func() bool { return true }
	rest := goneTerminalGrace - hangupGrace
	cases := map[string]struct {
		terminals []func() bool
		signalIn  int
		waits     []time.Duration
	}{
		"no terminal":                    {nil, 0, []time.Duration{hangupGrace}},
		"terminal still there":           {[]func() bool{there}, 0, []time.Duration{hangupGrace}},
		"terminal gone":                  {[]func() bool{there, gone}, 0, []time.Duration{hangupGrace, rest}},
		"signal at once":                 {[]func() bool{gone}, 1, []time.Duration{hangupGrace}},
		"signal long after the terminal": {[]func() bool{gone}, 2, []time.Duration{hangupGrace, rest}},
		"signal without a terminal":      {nil, 1, []time.Duration{hangupGrace}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var waited []time.Duration
			wait := recordedWaits(tc.terminals, &waited, func(number int) bool {
				if number == tc.signalIn {
					cancel()
				}
				return number == tc.signalIn
			})
			if got := wait.cancelled(ctx); got != (tc.signalIn > 0) || !slices.Equal(waited, tc.waits) {
				t.Fatalf("cancelled %t after %v, want %v", got, waited, tc.waits)
			}
		})
	}
}

// Pipes, files and buffers are no terminals, also behind the wrappers of the CLI.
func TestHangupWaitWatchesOnlyTerminals(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = read.Close(), write.Close() }()
	if newHangupWait(read, &lockedWriter{w: forDisplay(write, false)}, io.Discard, nil).onTerminal() {
		t.Fatal("a pipe was taken for a terminal")
	}
	if fileBehind(&lockedWriter{w: write}) != write || fileBehind(io.Discard) != nil {
		t.Fatal("wrong file behind a stream")
	}
}

// The output of a closed terminal fails before its signal: the run keeps the
// cause of the signal. Without one the failed output cancels it as before.
//
// roadmap: F3.4-AC2
func TestFailedOutputWaitsForTheSignal(t *testing.T) {
	for name, signalled := range map[string]bool{"signal": true, "no signal": false} {
		t.Run(name, func(t *testing.T) {
			command, hangUp := context.WithCancelCause(context.Background())
			defer hangUp(nil)
			ctx, cancel := context.WithCancel(command)
			defer cancel()
			var waited []time.Duration
			wait := recordedWaits(nil, &waited, func(int) bool {
				if signalled {
					hangUp(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
				}
				return signalled
			})
			failed := make(chan struct{})
			close(failed)
			if !closedWithin(t, cancelOnFailedOutput(ctx, failed, wait, cancel)) {
				t.Fatal("the wait did not end")
			}
			if ctx.Err() == nil || run.IsHangup(context.Cause(ctx)) != signalled {
				t.Fatalf("cause %v", context.Cause(ctx))
			}
		})
	}
}

// The end of the run ends the wait for an output that never failed.
func TestWaitForFailedOutputEndsWithTheRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := cancelOnFailedOutput(ctx, make(chan struct{}), hangupWait{}, func() { t.Error("the run was cancelled") })
	cancel()
	if !closedWithin(t, stopped) {
		t.Fatal("the goroutine outlived its run")
	}
}

// The parent of a server closes a pipe to stop it, which must take no time. Only
// the end of a terminal can announce a hangup.
//
// roadmap: F3.4-AC2
func TestOnlyATerminalDelaysTheEndOfServe(t *testing.T) {
	there := []func() bool{func() bool { return true }}
	for name, tc := range map[string]struct {
		terminals []func() bool
		waits     []time.Duration
	}{
		"pipe":     {nil, nil},
		"terminal": {there, []time.Duration{hangupGrace}},
	} {
		t.Run(name, func(t *testing.T) {
			var waited []time.Duration
			awaitInputEnd(context.Background(), strings.NewReader("ignored"), recordedWaits(tc.terminals, &waited, nil))
			if !slices.Equal(waited, tc.waits) {
				t.Fatalf("waited %v, want %v", waited, tc.waits)
			}
		})
	}
}
