//go:build unix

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

const pollInterval = 5 * time.Millisecond

// owner is the Unix ownership state: the group id equals the leader pid.
type owner struct {
	pgid   int
	goneMu sync.Mutex // guards gone and proven: Empty may run beside Terminate
	// gone latches once the group was observed empty, so a recycled group id
	// is never signalled afterwards.
	gone bool
	// proven latches once provenEmpty had proof; it implies gone.
	proven      bool
	kill        func(pid int, sig syscall.Signal) error
	onlyZombies func(pgid int) bool
}

func (t *Tree) attach(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if cmd.SysProcAttr.Pgid != 0 {
		return errors.New("proctree: SysProcAttr.Pgid must be zero; the tree owns a fresh group")
	}
	cmd.SysProcAttr.Setpgid = true
	t.kill, t.onlyZombies = syscall.Kill, onlyZombies
	return nil
}

func (t *Tree) started() error {
	t.pgid = t.cmd.Process.Pid
	return nil
}

// provenEmpty reports whether the group provably has no member that can run. It
// is stricter than groupEmpty, whose latch may rest on a process table that
// could not be read completely: an owned-process record is dropped on this
// answer (ADR-0083). It changes nothing for Terminate unless it proves the group
// empty.
func (t *Tree) provenEmpty() bool {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	if !t.proven && t.proveEmpty() {
		t.proven, t.gone = true, true
	}
	return t.proven
}

// proveEmpty needs goneMu. A number is not reused while a group still has it, so
// a live process with the reaped leader's pid proves the group ended too.
func (t *Tree) proveEmpty() bool {
	if t.leaderReaped() && t.kill(t.pgid, 0) == nil {
		return true
	}
	err := t.kill(-t.pgid, 0)
	return errors.Is(err, syscall.ESRCH) || (err == nil && t.onlyZombies(t.pgid))
}

func (t *Tree) groupEmpty() bool {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	if t.gone {
		return true
	}
	if t.leaderReaped() && t.kill(t.pgid, 0) == nil {
		// Our leader is reaped, so a live process with its pid is a stranger
		// and a group with that id is not ours.
		t.gone = true
		return true
	}
	err := t.kill(-t.pgid, 0)
	if errors.Is(err, syscall.ESRCH) || (err == nil && countLiveGroup(t.pgid) == 0) {
		// kill(-pgid, 0) also succeeds while a zombie nobody has reaped yet is in
		// the group (an orphan under an init that does not reap, as in many
		// containers). A zombie cannot run, so a group of only zombies is empty.
		// Where the group cannot be listed countLiveGroup answers 1: never "empty"
		// on a guess.
		t.gone = true
	}
	return t.gone
}

func (t *Tree) leaderReaped() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *Tree) signal(sig syscall.Signal) error {
	if t.groupEmpty() {
		return nil
	}
	if err := t.kill(-t.pgid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signalling process group with %s: %w", sig, err)
	}
	return nil
}

// waitEmpty polls until the group is empty, limit passes, ctx ends or
// escalate closes. It reports whether the group is empty.
func (t *Tree) waitEmpty(ctx context.Context, limit time.Duration, escalate <-chan struct{}) bool {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	exited := t.done
	for {
		if t.groupEmpty() {
			return true
		}
		select {
		case <-exited:
			exited = nil
		case <-tick.C:
		case <-timer.C:
			return t.groupEmpty()
		case <-ctx.Done():
			return t.groupEmpty()
		case <-escalate:
			return t.groupEmpty()
		}
	}
}

func (t *Tree) terminate(ctx context.Context, p Policy) (Outcome, error) {
	out := Outcome{Grace: p.grace()}
	start := time.Now()
	if t.groupEmpty() {
		out.Method = MethodAlreadyExited
		return out, nil
	}
	sigErr := t.signal(syscall.SIGTERM)
	if t.waitEmpty(ctx, out.Grace, p.Escalate) {
		out.Method = MethodGraceful
		out.Elapsed = time.Since(start)
		return out, sigErr
	}
	out.Method = MethodForced
	sigErr = errors.Join(sigErr, t.signal(syscall.SIGKILL))
	empty := t.waitEmpty(context.Background(), verifyBound, nil)
	out.Elapsed = time.Since(start)
	if !empty {
		out.Leaked = max(1, countGroup(t.pgid))
		return out, errors.Join(sigErr, &LeakError{Leaked: out.Leaked})
	}
	return out, sigErr
}
