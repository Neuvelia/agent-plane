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

// unseenBound is how long no member that can run may be seen, without proof that
// there is none, before Terminate stops waiting for one. It gives a parent or an
// init time to reap the zombies, after which the kernel itself answers.
const unseenBound = 100 * time.Millisecond

// groupState is what one look at the group tells Terminate.
type groupState int

const (
	// maybeLive: a member can run, or the group cannot be read completely.
	maybeLive groupState = iota
	// noneSeen: a complete listing shows no member that can run, but one that was
	// forked meanwhile could have escaped it.
	noneSeen
	// provenGone: no member can run.
	provenGone
)

// owner is the Unix ownership state: the group id equals the leader pid.
type owner struct {
	pgid int
	// goneMu guards gone and proven, because Empty may run beside Terminate. It is
	// never held while the process table is read: that can take long, and a signal
	// must not wait for it.
	goneMu sync.Mutex
	// gone latches once Terminate had proof that the group is empty, so a recycled
	// group id is never signalled afterwards.
	gone bool
	// proven latches once Empty's proof was seen; it implies gone. The two differ
	// only by lookAfterKill.
	proven bool
	kill   func(pid int, sig syscall.Signal) error
	// onlyZombies proves that the group has no member that can run; noneListed
	// says so of one complete listing, which is weaker.
	onlyZombies, noneListed func(pgid int) bool
	readProcess             func(pid int) (Process, error)
	// permit and watch are nil for a tree this process started. For a recorded
	// group (TerminateRecorded) permit must agree right before every signal, a
	// failed signal ends the termination, and watch runs at every look. Such a
	// Tree has one caller, so permit may read the process table under goneMu.
	permit func() error
	watch  func()
}

func (t *Tree) attach(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if cmd.SysProcAttr.Pgid != 0 {
		return errors.New("proctree: SysProcAttr.Pgid must be zero; the tree owns a fresh group")
	}
	cmd.SysProcAttr.Setpgid = true
	t.kill, t.onlyZombies, t.noneListed = syscall.Kill, onlyZombies, noneListed
	t.readProcess = ReadProcess
	return nil
}

func (t *Tree) started() error {
	t.pgid = t.cmd.Process.Pid
	return nil
}

// provenEmpty reports whether the group provably has no member that can run. An
// owned-process record is dropped on this answer (ADR-0083). It changes nothing
// for Terminate unless it proves the group empty.
func (t *Tree) provenEmpty() bool {
	if _, proven := t.latches(); proven {
		return true
	}
	empty, exists := t.askKernel()
	if empty || (exists && t.onlyZombies(t.pgid)) {
		t.latchProven()
		return true
	}
	return false
}

// askKernel asks about the group without listing it. A number is not reused while
// a group still has it, so a live process with the reaped leader's pid is a
// stranger and proves the group ended, as ESRCH does. Neither empty nor
// exists means that the group is there but not ours to signal.
func (t *Tree) askKernel() (empty, exists bool) {
	if t.leaderReaped() && t.kill(t.pgid, 0) == nil {
		return true, false
	}
	err := t.kill(-t.pgid, 0)
	return errors.Is(err, syscall.ESRCH), err == nil
}

func (t *Tree) leaderReaped() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// leaderEnded reports whether the leader has certainly ended. An empty group does
// not say so: the leader may have moved to another group of its session. A live
// process with the leader's pid may be a stranger, which counts as unknown.
func (t *Tree) leaderEnded() bool {
	if t.leaderReaped() {
		return true
	}
	leader, err := t.readProcess(t.pgid)
	return errors.Is(err, ErrNoProcess) || (err == nil && !leader.Live)
}

func (t *Tree) latches() (gone, proven bool) {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	return t.gone, t.proven
}

func (t *Tree) latchProven() {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	t.gone, t.proven = true, true
}

func (t *Tree) latchGone() {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	t.gone = true
}

// glance answers provenGone from the latch or the kernel, and otherwise says
// whether a listing shows a member that can run. kill(-pgid, 0) also succeeds for
// a zombie that nobody has reaped, as in containers whose init does not reap.
func (t *Tree) glance() groupState {
	if gone, _ := t.latches(); gone {
		return provenGone
	}
	if t.watch != nil {
		t.watch()
	}
	empty, exists := t.askKernel()
	switch {
	case empty:
		t.latchProven()
		return provenGone
	case exists && t.noneListed(t.pgid):
		return noneSeen
	}
	return maybeLive
}

// look needs the proof of Empty before it calls the group gone (ADR-0059,
// amendment for #412).
func (t *Tree) look() groupState {
	state := t.glance()
	if state == noneSeen && t.onlyZombies(t.pgid) {
		t.latchProven()
		return provenGone
	}
	return state
}

// lookAfterKill may be used once SIGKILL was sent to the group. From then on no
// member can add another one: Linux takes the same lock to signal a group and to
// add a child to it, and gives up a fork whose parent has a fatal signal pending.
// A complete listing without a live member is therefore proof, however many
// other programs keep forking.
//
// This holds only for members that got the signal. kill succeeds when it reached at
// least one member, so a member that we may not signal (one that became another
// user, unless we have CAP_KILL) can go on forking unnoticed. If it keeps handing
// over to a new child, the listing misses it and the group is called gone while a
// member runs. Empty does not rely on this rule.
func (t *Tree) lookAfterKill() groupState {
	state := t.glance()
	if state == noneSeen {
		t.latchGone()
		return provenGone
	}
	return state
}

// signal asks the kernel again right before it signals, because a listing takes
// long enough for the group to end and its number to be reused.
func (t *Tree) signal(sig syscall.Signal) error {
	t.goneMu.Lock()
	defer t.goneMu.Unlock()
	if t.gone {
		return nil
	}
	if empty, _ := t.askKernel(); empty {
		t.gone, t.proven = true, true
		return nil
	}
	if t.permit != nil {
		if err := t.permit(); err != nil {
			return err
		}
	}
	if err := t.kill(-t.pgid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signalling process group with %s: %w", sig, err)
	}
	return nil
}

// patiently answers noneSeen only after look has said so for unseenBound without a
// break, and maybeLive until then.
func patiently(look func() groupState, now func() time.Time) func() groupState {
	var since time.Time
	return func() groupState {
		state := look()
		if state != noneSeen {
			since = time.Time{}
			return state
		}
		if since.IsZero() {
			since = now()
		}
		if now().Sub(since) < unseenBound {
			return maybeLive
		}
		return noneSeen
	}
}

// waitGone polls look until it answers provenGone or patiently noneSeen, or until
// limit passes, ctx ends or escalate closes. It returns the last answer of look.
func (t *Tree) waitGone(ctx context.Context, limit time.Duration, escalate <-chan struct{}, look func() groupState) groupState {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	exited, patientLook := t.done, patiently(look, time.Now)
	for {
		if state := patientLook(); state != maybeLive {
			return state
		}
		select {
		case <-exited:
			exited = nil
		case <-tick.C:
		case <-timer.C:
			return look()
		case <-ctx.Done():
			return look()
		case <-escalate:
			return look()
		}
	}
}

func (t *Tree) terminate(ctx context.Context, p Policy) (Outcome, error) {
	out := Outcome{Grace: p.grace()}
	start := time.Now()
	first := t.look()
	out.LeaderEnded = first != maybeLive && t.leaderEnded()
	if first == provenGone {
		out.Method = MethodAlreadyExited
		return out, nil
	}
	sigErr := t.signal(syscall.SIGTERM)
	if t.permit != nil && sigErr != nil {
		return out, sigErr
	}
	stopped := t.waitGone(ctx, out.Grace, p.Escalate, t.look)
	if stopped == provenGone && sigErr != nil && t.leaderEnded() {
		// A signal that failed reached nobody, so the tree ended on its own. macOS
		// answers EPERM for a group of zombies: one that is just ending.
		out.Method, out.LeaderEnded = MethodAlreadyExited, true
		return out, nil
	}
	if stopped == provenGone {
		out.Method = MethodGraceful
		out.Elapsed = time.Since(start)
		return out, sigErr
	}
	look := t.lookAfterKill
	if err := t.signal(syscall.SIGKILL); err != nil {
		if t.permit != nil {
			return out, err
		}
		sigErr = errors.Join(sigErr, err)
		look = t.look
	}
	out.Method = MethodForced
	if stopped == noneSeen && look() == provenGone {
		// No complete listing showed a live member before SIGKILL or after it. A
		// member in the middle of a hand-over may still have been killed.
		out.Method = MethodGraceful
	}
	state := t.waitGone(context.Background(), verifyBound, nil, look)
	out.Elapsed = time.Since(start)
	if state != provenGone {
		out.Leaked = max(1, countGroup(t.pgid))
		return out, errors.Join(sigErr, &LeakError{Leaked: out.Leaked})
	}
	return out, sigErr
}
