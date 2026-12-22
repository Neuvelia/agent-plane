//go:build windows

package proctree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// unavailableGraceful is how long Terminate waits for a tree to leave by itself
// when no graceful request could be sent (no console), before forcing.
const unavailableGraceful = 500 * time.Millisecond

const pollInterval = 5 * time.Millisecond

// owner is the Windows ownership state: a Job Object holding the leader and
// every descendant (ADR-0028). The job handle is the only termination
// authority; no process is ever looked up by PID to be killed.
type owner struct {
	jobMu sync.Mutex
	job   syscall.Handle // zero once closed
	// leader is a SYNCHRONIZE handle to the leader, so exit is observable before
	// the leader is reaped; closed with the job.
	leader syscall.Handle
}

// beforeAdopt is a test seam: it runs after cmd.Start and before the child is
// owned. It is nil in production.
var beforeAdopt func()

// attach asks for a new process group, so CTRL_BREAK reaches only our tree, and
// for a suspended start, so the child cannot spawn before it is in the job.
func (*Tree) attach(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP | createSuspended
	return nil
}

// started runs with the child suspended. It creates the job, assigns the
// child, then resumes it. Any failure kills the child and fails the start.
func (t *Tree) started() error {
	if beforeAdopt != nil {
		beforeAdopt()
	}
	if err := t.adopt(); err != nil {
		return fmt.Errorf("owning process tree: %w", errors.Join(err, t.abort()))
	}
	go func() { // owned: ends when the leader has been reaped
		<-t.done
		t.closeJobIfEmpty()
	}()
	return nil
}

func (t *Tree) adopt() error {
	job, err := newKillOnCloseJob()
	if err != nil {
		return err
	}
	t.job = job
	if err := assignPID(job, t.cmd.Process.Pid); err != nil {
		return err
	}
	leader, err := syscall.OpenProcess(synchronize, false, uint32(t.cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	t.leader = leader
	return resumePID(t.cmd.Process.Pid)
}

// abort kills a child that could not be owned and releases the job. The child
// is suspended or in the job, so nothing it started can survive. It only waits
// for the child after a successful kill, so a failed kill cannot hang Start.
func (t *Tree) abort() error {
	defer t.closeJob()
	if err := t.cmd.Process.Kill(); err != nil {
		return fmt.Errorf("killing unowned child: %w", err)
	}
	_ = t.cmd.Wait() // the child was killed; its exit status is not the error
	return nil
}

func (t *Tree) closeJob() {
	t.jobMu.Lock()
	defer t.jobMu.Unlock()
	t.releaseLocked()
}

// releaseLocked closes the job and leader handles; jobMu must be held.
func (t *Tree) releaseLocked() {
	if t.job != 0 {
		closeHandle(t.job)
		t.job = 0
	}
	if t.leader != 0 {
		closeHandle(t.leader)
		t.leader = 0
	}
}

// active counts the processes still in the job. A closed job is empty. A query
// failure is never reported as empty: it counts as one live process.
func (t *Tree) active() uint32 {
	t.jobMu.Lock()
	defer t.jobMu.Unlock()
	if t.job == 0 {
		return 0
	}
	n, err := activeProcesses(t.job)
	if err != nil {
		return 1
	}
	return n
}

// provenEmpty relies on the job, whose count needs no process table.
func (t *Tree) provenEmpty() bool { return t.active() == 0 }

// closeJobIfEmpty releases the job once nothing is left in it. A descendant that
// outlived its leader keeps the job open so a later Terminate can still end it.
func (t *Tree) closeJobIfEmpty() {
	t.jobMu.Lock()
	defer t.jobMu.Unlock()
	if t.job == 0 {
		return
	}
	if n, err := activeProcesses(t.job); err == nil && n == 0 {
		t.releaseLocked()
	}
}

func (t *Tree) forceJob() error {
	t.jobMu.Lock()
	defer t.jobMu.Unlock()
	if t.job == 0 {
		return nil
	}
	if err := terminateJob(t.job); err != nil {
		return fmt.Errorf("terminating job object: %w", err)
	}
	return nil
}

// requestExit sends CTRL_BREAK to our own process group. It reports whether the
// request could be sent: without a console (service, detached runner) it cannot,
// and the caller falls back to a short wait before forcing. The group id is the
// leader's pid, so nothing is sent once the leader has exited: if every
// remaining member started its own group, no process owns that id and the
// console could fall back to a wider audience, including the runner.
func (t *Tree) requestExit() bool {
	if t.leaderExited() {
		return false
	}
	return requestBreak(t.cmd.Process.Pid) == nil
}

func (t *Tree) leaderExited() bool {
	t.jobMu.Lock()
	defer t.jobMu.Unlock()
	if t.leader == 0 {
		return true
	}
	ev, err := syscall.WaitForSingleObject(t.leader, 0)
	return err != nil || ev != syscall.WAIT_TIMEOUT
}

// waitEmpty polls until the job is empty, limit passes, ctx ends or escalate
// closes. It reports whether the job is empty.
func (t *Tree) waitEmpty(ctx context.Context, limit time.Duration, escalate <-chan struct{}) bool {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		if t.active() == 0 {
			return true
		}
		select {
		case <-tick.C:
		case <-timer.C:
			return t.active() == 0
		case <-ctx.Done():
			return t.active() == 0
		case <-escalate:
			return t.active() == 0
		}
	}
}

func (t *Tree) terminate(ctx context.Context, p Policy) (Outcome, error) {
	out := Outcome{Grace: p.grace()}
	start := time.Now()
	if t.active() == 0 {
		t.closeJob()
		out.Method = MethodAlreadyExited
		return out, nil
	}
	wait := out.Grace
	if !t.requestExit() {
		wait = min(wait, unavailableGraceful)
	}
	if t.waitEmpty(ctx, wait, p.Escalate) {
		return t.finish(out, MethodGraceful, start), nil
	}
	forceErr := t.forceJob()
	empty := t.waitEmpty(context.Background(), verifyBound, nil)
	if empty {
		// Also reap the leader, within what is left of the bound: the job is
		// empty, so a slow pipe drain is not a leak.
		select {
		case <-t.done:
		case <-time.After(max(0, verifyBound-time.Since(start))):
		}
		return t.finish(out, MethodForced, start), forceErr
	}
	out.Method = MethodForced
	out.Elapsed = time.Since(start)
	out.Leaked = max(1, int(t.active()))
	return out, errors.Join(forceErr, &LeakError{Leaked: out.Leaked})
}

// finish records a verified-empty tree and releases the job.
func (t *Tree) finish(out Outcome, m Method, start time.Time) Outcome {
	t.closeJob()
	out.Method = m
	out.Elapsed = time.Since(start)
	return out
}
