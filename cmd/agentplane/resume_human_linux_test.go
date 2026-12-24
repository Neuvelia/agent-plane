package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
)

// F3.3 T5 over real processes and a real terminal: a runner is killed while a
// human node waits, which only an interactive run can do.

// terminal opens a pseudo-terminal. What is written to keyboard is read from
// tty, and tty passes the terminal test of the command.
func terminal(t *testing.T) (keyboard, tty *os.File) {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = keyboard.Close() })
	var unlock, number int32
	for request, value := range map[uintptr]*int32{syscall.TIOCSPTLCK: &unlock, syscall.TIOCGPTN: &number} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, keyboard.Fd(), request, uintptr(unsafe.Pointer(value))); errno != 0 {
			t.Fatal(errno)
		}
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return keyboard, tty
}

// atTheTerminal runs the command in a child on a terminal and returns once it
// asks for the first decision, which follows the recorded request.
func atTheTerminal(t *testing.T, args ...string) *crashChild {
	t.Helper()
	_, tty := terminal(t)
	child := startCrashChildOn(t, tty, "TestCrashHelperProcess", "cli", true, args...)
	for !strings.HasPrefix(child.next(t), "Approval needed") {
	}
	return child
}

// recordedOf returns the events of one type.
func recordedOf(t *testing.T, s store.Store, id string, kind events.Type) []events.Event {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(record.Events, func(e events.Event) bool { return e.Type != kind })
}

// killedWhileAsking is a `run --resumable` of humanDoc killed at its prompt.
func killedWhileAsking(t *testing.T) (store.Store, string, string) {
	t.Helper()
	work, dir := t.TempDir(), t.TempDir()
	atTheTerminal(t, "run", writeHumanGraph(t, work, ""), "--store-dir", dir, "--resumable").kill()
	return store.Store{Dir: dir}, work, onlyRunID(t, dir)
}

// Acceptance criterion 3 of F3.3.
func TestResumeApprovesWaitingHumanNode(t *testing.T) {
	s, work, id := killedWhileAsking(t)
	code, out, errout := resumeCLI(t, s, id, "--approve", "ask")
	if code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	if got := fileText(t, filepath.Join(work, "after")); got != "approved\n" {
		t.Errorf("downstream received %q", got)
	}
	if got := fileText(t, filepath.Join(work, "w")); got != "ran\n" {
		t.Errorf("upstream ran %q", got)
	}
	asked := recordedOf(t, s, id, events.ApprovalRequested)
	decided := recordedOf(t, s, id, events.ApprovalDecided)
	started := recordedOf(t, s, id, events.NodeStarted)
	if len(asked) != 1 || len(decided) != 1 || decided[0].NodeRunID != asked[0].NodeRunID || len(started) != 3 {
		t.Errorf("asked %d, decided %d, started %d", len(asked), len(decided), len(started))
	}
}

func TestResumeWaitingNodeSurvivesEveryInterruption(t *testing.T) {
	s, _, id := killedWhileAsking(t)
	atTheTerminal(t, "runs", "resume", id, "--store-dir", s.Dir).kill()
	if code, out, errout := resumeCLI(t, s, id, "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	resumed := recordedOf(t, s, id, events.RunResumed)
	for _, e := range resumed {
		if waiting := e.Payload.(events.RunResumedPayload).Waiting; !slices.Equal(waiting, []string{"ask"}) {
			t.Errorf("waiting = %v", waiting)
		}
	}
	if len(resumed) != 2 || len(recordedOf(t, s, id, events.ApprovalRequested)) != 1 {
		t.Errorf("run_resumed %d times", len(resumed))
	}
}

const twoHumanDoc = `schema_version: 0
id: resumed-two
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf build-7"]}
    outputs: {stdout: {type: string, required: true}}
  one:
    type: human
    inputs: {build: {type: string, required: true}}
    config: {prompt: first question, context_inputs: [build]}
    outputs: {decision: {type: string}}
  two:
    type: human
    inputs: {build: {type: string, required: true}}
    config: {prompt: second question, context_inputs: [build]}
    outputs: {decision: {type: string}}
edges:
  - {from: w.outputs.stdout, to: one.inputs.build}
  - {from: w.outputs.stdout, to: two.inputs.build}
outputs: {}
`

// Of two waiting nodes one is decided by flag and the other at the prompt, which
// shows the recorded prompt and context.
func TestResumeDecidesByFlagAndAtThePrompt(t *testing.T) {
	dir := t.TempDir()
	s := store.Store{Dir: dir}
	_, tty := terminal(t)
	child := startCrashChildOn(t, tty, "TestCrashHelperProcess", "cli", true, "run", graphFile(t, twoHumanDoc), "--store-dir", dir, "--resumable", "--max-concurrency", "2")
	for !strings.HasPrefix(child.next(t), "Approval needed") {
	}
	id := onlyRunID(t, dir)
	awaitEvents(t, s, id, events.ApprovalRequested, 2)
	child.kill()

	keyboard, answers := terminal(t)
	if _, err := keyboard.WriteString("n\n"); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = answers
	t.Cleanup(func() { os.Stdin = old })
	code, out, errout := resumeCLI(t, s, id, "--approve", "one")
	for _, want := range []string{`Approval needed for node "two"`, "  second question", "  build: build-7"} {
		if !strings.Contains(errout, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, errout)
		}
	}
	if code != exitRun || strings.Contains(errout, `Approval needed for node "one"`) {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	verdicts := map[string]string{}
	for _, e := range recordedOf(t, s, id, events.ApprovalDecided) {
		verdicts[e.NodeID] = e.Payload.(events.ApprovalDecidedPayload).Decision
	}
	if verdicts["one"] != events.ApprovalApproved || verdicts["two"] != events.ApprovalRejected {
		t.Errorf("decisions %v", verdicts)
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
