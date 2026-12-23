//go:build linux || darwin

package proctree

import (
	"context"
	"errors"
	"fmt"
	"syscall"
)

// TerminateRecorded stops the process group a runner recorded, which this
// process did not start: the one exception to "only a tree this package created
// is signalled". leader is the recorded leader of the group (ADR-0083 decisions
// 3 and 5); the caller has compared the record's boot identity and pid
// namespace with this host.
//
// The sequence is that of Tree.Terminate. Before every signal the group is
// proven again: leader still leads it with the same start time, or a witness
// does, a member (pid and start time) listed earlier while the proof held.
// Without proof the call returns ErrProofLost and signals nothing more. A group
// that survives the sequence yields *LeakError only while the proof holds.
//
// As for a node, an interrupt does not shorten the grace: ctx cancelled before
// the first signal means that nothing is signalled and ctx's error is returned,
// and later it changes nothing here. Only Policy.Escalate, the second
// interrupt, skips the rest of the grace. The group of this process and that of
// its parent are refused with ErrRefused. A signal that cannot be sent ends the
// call with its error.
func TerminateRecorded(ctx context.Context, leader Identity, p Policy) (Outcome, error) {
	return terminateRecorded(ctx, leader, p, hostKernel())
}

// kernel is what TerminateRecorded asks of the machine; tests replace it.
type kernel struct {
	kill                    func(pid int, sig syscall.Signal) error
	read                    func(pid int) (Process, error)
	members                 func(pgid int) ([]Process, error)
	onlyZombies, noneListed func(pgid int) bool
	// refused lists the groups that are never signalled.
	refused func() ([]int, error)
}

func hostKernel() kernel {
	return kernel{
		kill: syscall.Kill, read: ReadProcess, members: GroupMembers,
		onlyZombies: onlyZombies, noneListed: noneListed, refused: commandGroups,
	}
}

// commandGroups names the group of this process and that of its parent. A parent
// outside this pid namespace (parent id 0) has no group that could be signalled
// here.
func commandGroups() ([]int, error) {
	groups := []int{syscall.Getpgrp()}
	parent := syscall.Getppid()
	if parent < 1 {
		return groups, nil
	}
	group, err := syscall.Getpgid(parent)
	switch {
	case errors.Is(err, syscall.ESRCH):
		return groups, nil // the parent is gone, and its group is not ours to name
	case err != nil:
		return nil, fmt.Errorf("reading the parent's process group: %w", err)
	}
	return append(groups, group), nil
}

func checkRecorded(pgid int, k kernel) error {
	if err := checkGroup(pgid); err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	refused, err := k.refused()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	for _, group := range refused {
		if pgid == group {
			return fmt.Errorf("%w: %d is the group of this command or of its parent", ErrRefused, pgid)
		}
	}
	return nil
}

func terminateRecorded(ctx context.Context, leader Identity, p Policy, k kernel) (Outcome, error) {
	if err := checkRecorded(leader.PID, k); err != nil {
		return Outcome{}, err
	}
	g := &recordedGroup{leader: leader, kernel: k, witnesses: map[Identity]struct{}{}}
	// done stays nil: the leader is not our child, so it is never "reaped by us".
	t := &Tree{owner: owner{
		pgid: leader.PID, kill: k.kill, onlyZombies: k.onlyZombies, noneListed: k.noneListed,
		readProcess: k.read, watch: g.watch, permit: func() error { return g.permit(ctx) },
	}}
	// Without ctx's cancellation: it must not end the grace.
	out, err := t.terminate(context.WithoutCancel(ctx), p)
	var leak *LeakError
	if errors.As(err, &leak) && g.prove() != nil {
		err = ErrProofLost // what is left may be another program's
	}
	return out, err
}

// recordedGroup holds the proof of one recorded process group.
type recordedGroup struct {
	leader    Identity
	kernel    kernel
	witnesses map[Identity]struct{}
	// signalled is set once the first signal is allowed.
	signalled bool
}

// member reports whether the process id names is still in the group.
func (g *recordedGroup) member(id Identity) bool {
	process, err := g.kernel.read(id.PID)
	return err == nil && process.Identity == id && process.Group == g.leader.PID
}

// prove succeeds while the recorded leader leads its group or a witness is still
// in it. Either shows that the group has not emptied since it was ours, so its
// number was not reused. A zombie counts: it still holds the group.
func (g *recordedGroup) prove() error {
	if g.member(g.leader) {
		return nil
	}
	for witness := range g.witnesses {
		if g.member(witness) {
			return nil
		}
	}
	return ErrProofLost
}

// watch makes witnesses of the members of the group. The proof comes after the
// listing: it then covers the time of the listing, so a list of a stranger's
// group never adds one. The latest proven list replaces the one before it, so
// that the set stays as small as the group however often its members change.
func (g *recordedGroup) watch() {
	members, err := g.kernel.members(g.leader.PID)
	if err != nil || g.prove() != nil {
		return
	}
	listed := map[Identity]struct{}{}
	for _, m := range members {
		if m.Group == g.leader.PID {
			listed[m.Identity] = struct{}{}
		}
	}
	if len(listed) > 0 {
		g.witnesses = listed
	}
}

// permit is asked right before a signal is sent.
func (g *recordedGroup) permit(ctx context.Context) error {
	if err := g.prove(); err != nil {
		return err
	}
	if !g.signalled && ctx.Err() != nil {
		return ctx.Err()
	}
	g.signalled = true
	return nil
}
