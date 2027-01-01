package proctree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
)

// Prepare adjusts a command before it starts, for example to add namespace
// flags. It runs before proctree sets its own SysProcAttr fields, which are
// merged afterwards and therefore win.
type Prepare func(cmd *exec.Cmd) error

// Tree is a started child and its process tree. The zero value and a nil
// *Tree are valid and mean "nothing was started".
type Tree struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error

	record recording

	mu sync.Mutex // serializes Terminate
	owner
}

// Start starts cmd and owns its tree. A start failure is returned unchanged so
// callers can classify it (for example *exec.Error).
func Start(cmd *exec.Cmd) (*Tree, error) {
	return StartWith(cmd, nil)
}

// StartWith runs prepare, then starts cmd and owns its tree.
func StartWith(cmd *exec.Cmd, prepare Prepare) (*Tree, error) {
	return StartRecorded(cmd, prepare, nil)
}

// StartRecorded is StartWith that also reports the process to recorder, which
// may be nil. Whatever the recorder does, the child is started and kept.
func StartRecorded(cmd *exec.Cmd, prepare Prepare, recorder Recorder) (*Tree, error) {
	if cmd == nil || cmd.Process != nil {
		return nil, errors.New("proctree: command is nil or already started")
	}
	if prepare != nil {
		if err := prepare(cmd); err != nil {
			return nil, fmt.Errorf("preparing process: %w", err)
		}
	}
	t := &Tree{cmd: cmd, done: make(chan struct{})}
	if err := t.attach(cmd); err != nil {
		return nil, err
	}
	t.record.starting(recorder)
	if err := cmd.Start(); err != nil {
		t.record.ended()
		return nil, err
	}
	if err := t.started(); err != nil {
		// Not recorded as ended: a child was started, and nothing here has
		// seen its group empty.
		return nil, err
	}
	// Before the goroutine below, the only one that reaps the child: until then
	// an exited child is a zombie, which keeps its pid and start time.
	t.record.started(cmd.Process.Pid)
	t.record.track(recorder, t.Empty)
	go func() {
		t.waitErr = cmd.Wait()
		close(t.done)
	}()
	keep(recorder, cmd.Dir, t)
	return t, nil
}

// Wait returns cmd.Wait's result once the leader has exited and its output
// pipes are drained or abandoned after cmd.WaitDelay. It may be called any
// number of times.
func (t *Tree) Wait() error {
	if t == nil || t.cmd == nil {
		return nil
	}
	<-t.done
	return t.waitErr
}

// Terminate stops the tree: request, bounded grace, force, verify. It is
// idempotent; a nil Tree, an exited tree and repeated calls succeed with
// MethodAlreadyExited. ctx only shortens the grace; it does not decide why the
// process is being stopped.
func (t *Tree) Terminate(ctx context.Context, p Policy) (Outcome, error) {
	if t == nil || t.cmd == nil {
		return Outcome{Method: MethodAlreadyExited, Grace: p.grace()}, nil
	}
	out, err := t.terminateOnce(ctx, p)
	// Outside mu, so a recorder that takes its time blocks no other caller.
	if t.record.entry != nil && out.Leaked == 0 {
		t.Empty()
	}
	return out, err
}

func (t *Tree) terminateOnce(ctx context.Context, p Policy) (Outcome, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.terminate(ctx, p)
}

// Settle looks once, without a signal, whether the group of a recorded process
// is empty and tells its Tracker. Call it after Wait and after any Terminate; a
// member that is left is not touched. Without a Tracker it does nothing, so no
// process table is read, and a nil Tree is valid.
func (t *Tree) Settle() {
	if t != nil && t.record.settle != nil {
		t.record.settle()
	}
}

// Empty reports whether the tree provably has no member left that can run, and
// tells the recorder when it has none. It signals nothing and waits neither for
// a Terminate in progress nor for an Ended call of another caller, which may
// still be running when it returns true. Any doubt answers false, a process
// table that cannot be read completely included, even after a Terminate that
// reported success. A nil or never started Tree is empty.
func (t *Tree) Empty() bool {
	if t == nil || t.cmd == nil {
		return true
	}
	if !t.provenEmpty() {
		return false
	}
	t.record.ended()
	return true
}
