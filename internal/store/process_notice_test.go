//go:build !windows

package store

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// stuckWarnings is a stderr that nobody reads until release is closed.
type stuckWarnings struct {
	release chan struct{}
	lines   lockedBuffer
}

func (w *stuckWarnings) Write(p []byte) (int, error) {
	<-w.release
	return w.lines.Write(p)
}

// stick replaces the run's stderr with one that blocks, and the bounded wait
// with one that gives up at once.
func stick(r *recordedRun) (warnings *stuckWarnings, waited chan struct{}) {
	warnings, waited = &stuckWarnings{release: make(chan struct{})}, make(chan struct{}, 8)
	r.processes.warnings = warnings
	r.processes.ops.wait = func(<-chan struct{}) { waited <- struct{}{} }
	return warnings, waited
}

// returns fails the test if call waits for the blocked writer.
func returns(t *testing.T, name string, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // a hang guard, not a synchronization
		t.Fatalf("%s waits for the blocked warnings writer", name)
	}
}

func requireOneLineOnceRead(t *testing.T, r *recordedRun, warnings *stuckWarnings, reason incompleteReason) {
	t.Helper()
	close(warnings.release)
	waitForNotice(r.processes.printed)
	r.stderr = &warnings.lines
	r.processes.ops.wait = waitForNotice
	r.requireOneWarning(string(reason))
}

func TestBlockedWarningsNeverHoldTheLogOrClose(t *testing.T) {
	r := startRecordedRun(t, failingLogStore(t))
	warnings, waited := stick(r)
	returns(t, "Append", r.failLog)
	returns(t, "Starting", func() {
		entry := r.Processes().Recorder(ProcessShell, "a").Starting()
		entry.Started(proctree.Identity{PID: 4001, Start: 1})
		entry.Ended()
	})
	returns(t, "Close", func() { _ = r.Close() })
	if len(waited) != 1 {
		t.Fatalf("Close waited %d times, want once", len(waited))
	}
	requireOneLineOnceRead(t, r, warnings, logFailed)
}

func TestBlockedWarningsNeverHoldAProcessStart(t *testing.T) {
	for name, fails := range map[string]processLineType{"starting": startingLine, "started": startedLine, "ended": endedLine} {
		t.Run(name, func(t *testing.T) {
			r := startRecordedRun(t, Store{Dir: t.TempDir()})
			warnings, _ := stick(r)
			r.file.fail = failLineOf(fails)
			returns(t, name, func() {
				entry := r.Processes().Recorder(ProcessShell, "a").Starting()
				entry.Started(proctree.Identity{PID: 4001, Start: 1})
				entry.Ended()
			})
			returns(t, "Close", func() { _ = r.Close() })
			requireOneLineOnceRead(t, r, warnings, writeFailed)
		})
	}
}

// failLineOf fails the write of the first line of type kind.
func failLineOf(kind processLineType) func([]byte) (int, error) {
	return func(data []byte) (int, error) {
		if strings.Contains(string(data), `"type":"`+string(kind)+`"`) {
			return 0, syscall.ENOSPC
		}
		return len(data), nil
	}
}
