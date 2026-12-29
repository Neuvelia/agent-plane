//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// ADR-0091 over real processes and signals: a hangup of a resumable run leaves it
// interrupted, not cancelled. Terminals are in hangup_terminal_linux_test.go.

// liveCommand is the built CLI while it runs, ended by the hang guard.
type liveCommand struct {
	command *exec.Cmd
	cancel  context.CancelFunc
	stderr  *bytes.Buffer
}

// startCommand starts the built CLI. prepare, when given, changes the command.
func startCommand(t *testing.T, prepare func(*exec.Cmd), args ...string) liveCommand {
	t.Helper()
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("SIGHUP is ignored in this test process")
	}
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	t.Cleanup(cancel)
	live := liveCommand{command: exec.CommandContext(ctx, builtCLI(t), args...), cancel: cancel, stderr: &bytes.Buffer{}}
	live.command.Stderr = live.stderr
	if prepare != nil {
		prepare(live.command)
	}
	if err := live.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.command.Process.Kill() })
	return live
}

func (l liveCommand) signal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := l.command.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

func (l liveCommand) requireExit(t *testing.T, want int) {
	t.Helper()
	_ = l.command.Wait() // the exit code says how it ended
	if code := l.command.ProcessState.ExitCode(); code != want {
		t.Fatalf("exit %d, want %d\n%s", code, want, l.stderr)
	}
}

// awaitEvents returns once the stored log of a live run holds count events.
func awaitEvents(t *testing.T, s store.Store, id string, kind events.Type, count int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		record, err := s.Read(id)
		if err == nil && len(slices.DeleteFunc(record.Events, func(e events.Event) bool { return e.Type != kind })) >= count {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("fewer than %d %s events: %v", count, kind, err)
		}
	}
}

// afterHangup is the stored log from the last run_interrupted on, each fact as
// its type and node, with a terminal node status.
func afterHangup(t *testing.T, s store.Store, id string) []string {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var facts []string
	for _, e := range record.Events {
		fact := string(e.Type)
		if e.NodeID != "" {
			fact += " " + e.NodeID
		}
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok {
			fact += " " + p.Status
		}
		if e.Type == events.RunInterrupted {
			facts = nil
		}
		facts = append(facts, fact)
	}
	return facts
}

// requireHungUp requires the stored run to have no end and exactly the
// facts want after its last run_interrupted.
func requireHungUp(t *testing.T, s store.Store, id string, want ...string) {
	t.Helper()
	if got := afterHangup(t, s, id); !slices.Equal(got, append([]string{"run_interrupted"}, want...)) {
		t.Fatalf("after the hangup: %v, want %v", got, want)
	}
	record, err := s.Read(id)
	if err != nil || record.Summary.Status != "interrupted" {
		t.Fatalf("status %q, %v", record.Summary.Status, err)
	}
}

// requireCancelled requires a run that a signal cancelled, without the event.
func requireCancelled(t *testing.T, s store.Store, id string) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	facts := reduceDurable(wireOfTyped(t, record.Events))
	if facts.RunStatus != "cancelled" || facts.RunReason != "interrupt" || slices.Contains(facts.Types, "run_interrupted") {
		t.Fatalf("stored run %q (%q): %v", facts.RunStatus, facts.RunReason, facts.Types)
	}
}

// hungPair is a live run of a node that ended, one that is held and one that
// needs the held one.
type hungPair struct {
	liveCommand
	s    store.Store
	work string
	id   string
	held hold
	pid  int
}

func startPair(t *testing.T, flags ...string) hungPair {
	t.Helper()
	p := hungPair{s: store.Store{Dir: t.TempDir()}, work: t.TempDir(), held: newHold(t)}
	doc := "schema_version: 0\nid: hangup-pair\ninputs: {}\nnodes:\n" +
		shellNode(p.work, "ended", "printf done") +
		shellNode(p.work, "held", p.held.script()+"; printf held") +
		shellNode(p.work, "after", `printf '%s>after' "$IN"`, "in") +
		"edges:\n  - {from: held.outputs.stdout, to: after.inputs.in}\noutputs: {last: {from: after.outputs.stdout}}\n"
	p.liveCommand = startCommand(t, nil, append([]string{"run", graphFile(t, doc), "--store-dir", p.s.Dir, "--max-concurrency", "4"}, flags...)...)
	p.pid = p.held.await(t, nil)
	p.id = onlyRunID(t, p.s.Dir)
	awaitEnded(t, p.s, p.id, "ended")
	return p
}

// Validation 1 of ADR-0091, and a hangup of the resumed run (7).
//
// roadmap: F3.4-AC1, F3.4-AC2, F3.3-AC1, F3.3-AC2
func TestHangupInterruptsAResumableRun(t *testing.T) {
	p := startPair(t, "--resumable")
	p.signal(t, syscall.SIGHUP)
	p.requireExit(t, exitInterrupted)
	if testenv.ProcessAlive(p.pid) {
		t.Errorf("process %d is still alive", p.pid)
	}
	requireHungUp(t, p.s, p.id, "process_terminated held", "node_finished ended succeeded")
	if command := "tarmind runs resume " + p.id + " --store-dir " + p.s.Dir; !strings.Contains(p.stderr.String(), "Run interrupted (hangup)\n") || !strings.Contains(p.stderr.String(), command) {
		t.Errorf("stderr: %s", p.stderr)
	}
	requireInterruptedForReaders(t, p.s, p.id)

	before := logBytes(t, p.s, p.id)
	if code, document, _ := resumeJSON(t, p.s, p.id); code != exitRun || document.Error == nil || !slices.Equal(document.Error.Nodes, []string{"held"}) {
		t.Fatalf("resume without --retry: code=%d %+v", code, document.Error)
	}
	if logBytes(t, p.s, p.id) != before {
		t.Fatal("a refused resume changed the log")
	}

	again := startCommand(t, nil, "runs", "resume", p.id, "--store-dir", p.s.Dir, "--retry", "held")
	p.held.await(t, nil)
	again.signal(t, syscall.SIGHUP)
	again.requireExit(t, exitInterrupted)
	requireHungUp(t, p.s, p.id, "process_terminated held")
	if got := len(recordedOf(t, p.s, p.id, events.RunInterrupted)); got != 2 {
		t.Fatalf("%d run_interrupted, want one per process", got)
	}

	open(t, p.held)
	code, document, errout := resumeJSON(t, p.s, p.id, "--retry", "held")
	if code != exitOK || len(document.Outputs) != 1 || document.Outputs[0].Value != "held>after" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	executed(t, p.work, map[string]int{"ended": 1, "held": 3, "after": 1})
}

// requireInterruptedForReaders checks the commands that read the store.
func requireInterruptedForReaders(t *testing.T, s store.Store, id string) {
	t.Helper()
	for command, want := range map[string]string{
		"show " + id: "Run interrupted (hangup)", "list": "interrupted",
		"export " + id + " --format json": `"status": "interrupted"`,
	} {
		args := append(append([]string{"runs"}, strings.Fields(command)...), "--store-dir", s.Dir)
		code, out, errout := cli(t, args...)
		if code != exitOK || !strings.Contains(out+errout, want) {
			t.Errorf("runs %s: code=%d, want %q in\n%s%s", command, code, want, out, errout)
		}
		if strings.HasPrefix(command, "export") && strings.Contains(out, `"reason": "hangup"`) {
			t.Errorf("the export has a reason: %s", out)
		}
	}
}

// Validation 3 of ADR-0091.
//
// roadmap: F3.4-AC2
func TestHangupCancelsTheSameRunWithoutResumable(t *testing.T) {
	p := startPair(t)
	p.signal(t, syscall.SIGHUP)
	p.requireExit(t, exitInterrupted)
	requireCancelled(t, p.s, p.id)
}
