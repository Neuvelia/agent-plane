package main

import (
	"context"
	"io"
	"os"
	"time"

	"golang.org/x/term"
)

// A closing terminal ends the input and fails the output just before its SIGHUP
// arrives (#509, #533). The approval prompt, `--watch` and `serve` react to that
// by themselves, so each first waits for the signal (ADR-0091 decision 8).
const (
	// hangupGrace is the wait after any stream ended. Ctrl+D waits this long too.
	hangupGrace = 250 * time.Millisecond
	// goneTerminalGrace is the whole wait when the stream was a terminal and no
	// longer is one: the signal is then certain to be on its way.
	goneTerminalGrace = 5 * time.Second
)

// hangupWait waits for the signal of a terminal that may have closed. The zero
// value watches no terminal and waits for hangupGrace.
type hangupWait struct {
	// terminals probe the watched streams that were terminals at the start.
	terminals []func() bool
	// after replaces time.After in tests; nil uses it.
	after func(time.Duration) <-chan time.Time
}

// newHangupWait watches those of streams that are terminals now. A stream is an
// io.Reader or an io.Writer.
func newHangupWait(streams ...any) hangupWait {
	var wait hangupWait
	for _, stream := range streams {
		file := fileBehind(stream)
		if file == nil {
			continue
		}
		probe := func() bool { return term.IsTerminal(int(file.Fd())) }
		if probe() {
			wait.terminals = append(wait.terminals, probe)
		}
	}
	return wait
}

// fileBehind is the file that a stream of the command reads or writes; nil when
// there is none.
func fileBehind(stream any) *os.File {
	if writer, ok := stream.(io.Writer); ok {
		if locked, ok := writer.(*lockedWriter); ok {
			return fileBehind(locked.w)
		}
		stream = exactBytes(writer)
	}
	file, _ := stream.(*os.File)
	return file
}

// onTerminal reports whether a watched stream was a terminal.
func (w hangupWait) onTerminal() bool { return len(w.terminals) > 0 }

// terminalGone reports whether a watched terminal is none any more. A query of
// its attributes fails after a hangup and still works after Ctrl+D.
func (w hangupWait) terminalGone() bool {
	for _, probe := range w.terminals {
		if !probe() {
			return true
		}
	}
	return false
}

// cancelled waits until ctx is cancelled or the time for its signal is over, and
// reports whether it was cancelled. It starts no goroutine.
func (w hangupWait) cancelled(ctx context.Context) bool {
	if w.elapses(ctx, hangupGrace) && w.terminalGone() {
		w.elapses(ctx, goneTerminalGrace-hangupGrace)
	}
	return ctx.Err() != nil
}

// elapses waits for duration and reports whether it passed before ctx ended.
func (w hangupWait) elapses(ctx context.Context, duration time.Duration) bool {
	after := w.after
	if after == nil {
		after = time.After
	}
	select {
	case <-ctx.Done():
		return false
	case <-after(duration):
		return true
	}
}
