package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// ADR-0091 decision 8 over real terminals: when one closes, its stream ends or
// fails before the SIGHUP arrives, and the run must still be interrupted.

// heldTerminal is a terminal whose other end the test reads and can close.
type heldTerminal struct {
	keyboard, tty *os.File
	lines         <-chan string
}

func newHeldTerminal(t *testing.T) heldTerminal {
	t.Helper()
	blocking, tty := terminal(t)
	keyboard := pollable(t, blocking)
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(keyboard)
		for scanner.Scan() { // read to the end, or a full terminal would block the CLI
			select {
			case lines <- scanner.Text():
			default: // nobody looks for a line any more
			}
		}
	}()
	return heldTerminal{keyboard: keyboard, tty: tty, lines: lines}
}

// pollable replaces file, whose reads block in the kernel and would keep it open,
// by one that Close really closes.
func pollable(t *testing.T, file *os.File) *os.File {
	t.Helper()
	copied, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseOnExec(copied)
	if err := errors.Join(syscall.SetNonblock(copied, true), file.Close()); err != nil {
		t.Fatal(err)
	}
	replaced := os.NewFile(uintptr(copied), "terminal")
	t.Cleanup(func() { _ = replaced.Close() })
	return replaced
}

// await returns once the terminal showed text.
func (h heldTerminal) await(t *testing.T, text string) {
	t.Helper()
	guard := time.After(hangGuard)
	for {
		select {
		case line, ok := <-h.lines:
			if !ok {
				t.Fatalf("the terminal never showed %q", text)
			}
			if strings.Contains(line, text) {
				return
			}
		case <-guard:
			t.Fatalf("the terminal did not show %q in time", text)
		}
	}
}

// control makes the terminal the controlling one of the command and its three
// streams, except those that the caller has set to something else.
func (h heldTerminal) control(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Stdin = h.tty
	if cmd.Stdout == nil {
		cmd.Stdout, cmd.Stderr = h.tty, h.tty
	}
}

// hangUp closes the terminal as a closed window or a lost connection does.
func (h heldTerminal) hangUp(t *testing.T) {
	t.Helper()
	if err := h.keyboard.Close(); err != nil {
		t.Fatal(err)
	}
}

// askOnTerminal runs the command on a terminal of its own until it waits for the
// decision. asked is the event that this process has then recorded.
func askOnTerminal(t *testing.T, s store.Store, asked events.Type, args ...string) (liveCommand, heldTerminal) {
	t.Helper()
	held := newHeldTerminal(t)
	live := startCommand(t, held.control, args...)
	held.await(t, "Approval needed")
	awaitEvents(t, s, onlyRunID(t, s.Dir), asked, 1)
	return live, held
}

// Validation 2 of ADR-0091, for `run` and for `runs resume`.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestClosedTerminalLeavesTheApprovalUndecided(t *testing.T) {
	work, s := t.TempDir(), store.Store{Dir: t.TempDir()}
	live, held := askOnTerminal(t, s, events.ApprovalRequested, "run", writeHumanGraph(t, work, ""), "--store-dir", s.Dir, "--resumable")
	held.hangUp(t)
	live.requireExit(t, exitInterrupted)
	id := onlyRunID(t, s.Dir)
	requireHungUp(t, s, id)

	again, held := askOnTerminal(t, s, events.RunResumed, "runs", "resume", id, "--store-dir", s.Dir)
	held.hangUp(t)
	again.requireExit(t, exitInterrupted)
	requireHungUp(t, s, id)

	if code, out, errout := resumeCLI(t, s, id, "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	if got := fileText(t, filepath.Join(work, "w")); got != "ran\n" {
		t.Errorf("upstream ran %q", got)
	}
}

// Ctrl+D closes nothing: the prompt ends undecided and the run fails, as before.
//
// roadmap: F3.4-AC2
func TestEndOfInputAtTheTerminalStillEndsTheNode(t *testing.T) {
	s := store.Store{Dir: t.TempDir()}
	live, held := askOnTerminal(t, s, events.ApprovalRequested, "run", writeHumanGraph(t, t.TempDir(), ""), "--store-dir", s.Dir, "--resumable")
	if _, err := held.keyboard.WriteString("\x04"); err != nil {
		t.Fatal(err)
	}
	live.requireExit(t, exitRun)
	id := onlyRunID(t, s.Dir)
	if len(recordedOf(t, s, id, events.RunFinished)) != 1 || len(recordedOf(t, s, id, events.RunInterrupted)) != 0 {
		t.Fatal("the run was not ended by its undecided node")
	}
}

// The node prints without a pause, so --watch often fails to write before the
// signal is taken. That is a race, hence the repetition;
// TestFailedOutputWaitsForTheSignal forces the order.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestClosedTerminalInterruptsAWatchedRunThatPrints(t *testing.T) {
	for range 4 {
		closeWatchingTerminal(t)
	}
}

func closeWatchingTerminal(t *testing.T) {
	t.Helper()
	s, held := store.Store{Dir: t.TempDir()}, newHeldTerminal(t)
	doc := "schema_version: 0\nid: hangup-watch\ninputs: {}\nnodes:\n" +
		shellNode(t.TempDir(), "steady", "while :; do echo tick; done") + "edges: []\noutputs: {}\n"
	live := startCommand(t, held.control, "run", graphFile(t, doc), "--store-dir", s.Dir, "--resumable", "--watch")
	held.await(t, "tick")
	held.hangUp(t)
	live.requireExit(t, exitInterrupted)
	id := onlyRunID(t, s.Dir)
	if facts := afterHangup(t, s, id); facts[0] != "run_interrupted" || len(recordedOf(t, s, id, events.RunFinished)) != 0 {
		t.Fatalf("the run was not interrupted: ends with %v", facts[max(0, len(facts)-5):])
	}
}

// Validation 8 of ADR-0091 for a server that was started in a terminal.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestClosedTerminalInterruptsTheRunsOfServe(t *testing.T) {
	held := newHeldTerminal(t)
	server := startHungServer(t, held.tty, held.control)
	held.hangUp(t)
	server.requireServerExit(t)
	requireHungUp(t, server.s, server.id, "process_terminated held")
}
