//go:build linux || darwin

package proctree

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"syscall"
	"testing"
	"time"
)

// recordedPGID is the group of the fake machine. No signal of these tests
// reaches a real process: every kernel access goes to fakeKernel.
const recordedPGID = 4000

var recordedLeader = Identity{PID: recordedPGID, Start: 7}

// fakeKernel is a process table that changes when a signal is sent.
type fakeKernel struct {
	processes map[int]Process
	sent      []syscall.Signal
	onSignal  map[syscall.Signal]func(*fakeKernel)
	killErr   error
}

func member(pid int, start uint64, group int) Process {
	return Process{Identity: Identity{PID: pid, Start: start}, Group: group, Live: true}
}

// newFakeKernel holds the recorded leader and one child in its group.
func newFakeKernel() *fakeKernel {
	f := &fakeKernel{processes: map[int]Process{}, onSignal: map[syscall.Signal]func(*fakeKernel){}}
	f.put(member(recordedPGID, 7, recordedPGID), member(4001, 8, recordedPGID))
	return f
}

func (f *fakeKernel) put(processes ...Process) {
	for _, p := range processes {
		f.processes[p.PID] = p
	}
}

// stranger replaces everything by another program that reuses the group number.
func (f *fakeKernel) stranger() {
	f.processes = map[int]Process{}
	f.put(member(recordedPGID, 900, recordedPGID), member(4001, 901, recordedPGID))
}

func (f *fakeKernel) group(pgid int) []Process {
	var members []Process
	for _, p := range f.processes {
		if p.Group == pgid {
			members = append(members, p)
		}
	}
	return members
}

func (f *fakeKernel) kernel() kernel {
	return kernel{
		kill: f.kill,
		read: func(pid int) (Process, error) {
			if p, ok := f.processes[pid]; ok {
				return p, nil
			}
			return Process{}, ErrNoProcess
		},
		members:     func(pgid int) ([]Process, error) { return f.group(pgid), nil },
		onlyZombies: func(pgid int) bool { return !anyLive(f.group(pgid)) },
		noneListed:  func(pgid int) bool { return !anyLive(f.group(pgid)) },
		refused:     func() ([]int, error) { return []int{50, 60}, nil },
	}
}

func (f *fakeKernel) kill(pid int, sig syscall.Signal) error {
	if len(f.group(-pid)) == 0 {
		return syscall.ESRCH
	}
	if sig == 0 {
		return nil
	}
	f.sent = append(f.sent, sig)
	if f.killErr != nil {
		return f.killErr
	}
	if change := f.onSignal[sig]; change != nil {
		change(f)
	}
	return nil
}

func (f *fakeKernel) terminate(ctx context.Context, p Policy) (Outcome, error) {
	return terminateRecorded(ctx, recordedLeader, p, f.kernel())
}

// forced runs out of its grace at once; it is not a synchronization.
var forced = Policy{Grace: 10 * time.Millisecond}

func die(f *fakeKernel) { f.processes = map[int]Process{} }

var (
	term = []syscall.Signal{syscall.SIGTERM}
	both = []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}
)

func TestRecordedGroupProofBeforeEverySignal(t *testing.T) {
	leaderGone := func(f *fakeKernel) { delete(f.processes, recordedPGID) }
	cases := map[string]struct {
		before  func(*fakeKernel)
		atTERM  func(*fakeKernel)
		atKILL  func(*fakeKernel)
		sent    []syscall.Signal
		method  Method
		wantErr error
	}{
		"ends on request":                    {atTERM: die, sent: term, method: MethodGraceful},
		"ignores the request":                {atKILL: die, sent: both, method: MethodForced},
		"already empty":                      {before: die, method: MethodAlreadyExited},
		"leader exits, witness stays":        {atTERM: leaderGone, atKILL: die, sent: both, method: MethodForced},
		"number reused by a stranger":        {atTERM: (*fakeKernel).stranger, sent: term, wantErr: ErrProofLost},
		"proof lost before the first signal": {before: (*fakeKernel).stranger, wantErr: ErrProofLost},
		"leader has another start time": {
			before:  func(f *fakeKernel) { f.put(member(recordedPGID, 8, recordedPGID)); delete(f.processes, 4001) },
			wantErr: ErrProofLost,
		},
		"leader no longer leads its group": {
			before:  func(f *fakeKernel) { f.put(member(recordedPGID, 7, 77)) },
			wantErr: ErrProofLost,
		},
		"witness pid reused": {
			atTERM: func(f *fakeKernel) { leaderGone(f); f.put(member(4001, 99, recordedPGID)) },
			sent:   term, wantErr: ErrProofLost,
		},
		"witness left the group": {
			atTERM: func(f *fakeKernel) { leaderGone(f); f.put(member(4001, 8, 77), member(4002, 20, recordedPGID)) },
			sent:   term, wantErr: ErrProofLost,
		},
		"survives SIGKILL":                    {sent: both, method: MethodForced, wantErr: &LeakError{}},
		"what survives SIGKILL is a stranger": {atKILL: (*fakeKernel).stranger, sent: both, wantErr: ErrProofLost},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeKernel()
			f.onSignal[syscall.SIGTERM], f.onSignal[syscall.SIGKILL] = tc.atTERM, tc.atKILL
			if tc.before != nil {
				tc.before(f)
			}
			out, err := f.terminate(context.Background(), forced)
			var leak *LeakError
			switch {
			case errors.As(tc.wantErr, &leak):
				if !errors.As(err, &leak) {
					t.Fatalf("error %v, want a leak", err)
				}
			case !errors.Is(err, tc.wantErr):
				t.Fatalf("error %v, want %v", err, tc.wantErr)
			}
			if !slices.Equal(f.sent, tc.sent) {
				t.Fatalf("sent %v, want %v", f.sent, tc.sent)
			}
			if tc.method != "" && out.Method != tc.method {
				t.Fatalf("method %s, want %s", out.Method, tc.method)
			}
		})
	}
}

// A child forked after the request is seen while the leader still proves the
// group, and proves it once the leader and the first child are gone.
func TestAMemberForkedDuringTheGraceBecomesAWitness(t *testing.T) {
	f := newFakeKernel()
	g := &recordedGroup{leader: recordedLeader, kernel: f.kernel(), witnesses: map[Identity]struct{}{}}
	g.watch()
	f.put(member(4002, 30, recordedPGID))
	g.watch()
	delete(f.processes, recordedPGID)
	delete(f.processes, 4001)
	if err := g.prove(); err != nil {
		t.Fatal(err)
	}
}

func TestAListingOfAStrangerNeverMakesAWitness(t *testing.T) {
	f := newFakeKernel()
	f.stranger()
	g := &recordedGroup{leader: recordedLeader, kernel: f.kernel(), witnesses: map[Identity]struct{}{}}
	g.watch()
	if len(g.witnesses) != 0 || !errors.Is(g.prove(), ErrProofLost) {
		t.Fatalf("witnesses %v", g.witnesses)
	}
}

func TestEPERMEndsTheCallAfterOneAttempt(t *testing.T) {
	f := newFakeKernel()
	f.killErr = syscall.EPERM
	_, err := f.terminate(context.Background(), forced)
	if !errors.Is(err, fs.ErrPermission) || !slices.Equal(f.sent, term) {
		t.Fatalf("sent %v, err %v", f.sent, err)
	}
}

func TestInterruptBeforeTheFirstSignalSendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := newFakeKernel()
	if _, err := f.terminate(ctx, forced); !errors.Is(err, context.Canceled) || len(f.sent) != 0 {
		t.Fatalf("sent %v, err %v", f.sent, err)
	}
}

// The group ends at the fifth listing after the request. An interrupt that ended
// the grace would get the kill in first; the hour of grace never runs out.
func TestAnInterruptAfterTheRequestLeavesTheGrace(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newFakeKernel()
	asked, listings := false, 0
	f.onSignal[syscall.SIGTERM] = func(*fakeKernel) { asked = true; cancel() }
	k := f.kernel()
	k.members = func(pgid int) ([]Process, error) {
		if asked {
			if listings++; listings == 5 {
				die(f)
			}
		}
		return f.group(pgid), nil
	}
	out, err := terminateRecorded(ctx, recordedLeader, Policy{Grace: time.Hour}, k)
	if err != nil || out.Method != MethodGraceful || !slices.Equal(f.sent, term) {
		t.Fatalf("%+v sent %v err %v", out, f.sent, err)
	}
}

func TestASecondInterruptSkipsTheRestOfTheGrace(t *testing.T) {
	escalate := make(chan struct{})
	f := newFakeKernel()
	f.onSignal[syscall.SIGTERM] = func(*fakeKernel) { close(escalate) }
	f.onSignal[syscall.SIGKILL] = die
	// An hour of grace: only the escalation can end it within the test timeout.
	out, err := f.terminate(context.Background(), Policy{Grace: time.Hour, Escalate: escalate})
	if err != nil || out.Method != MethodForced || !slices.Equal(f.sent, both) {
		t.Fatalf("%+v sent %v err %v", out, f.sent, err)
	}
}

// The group is ours when the listing starts and a stranger's when it returns.
func TestAListingThatReturnsAStrangerMakesNoWitness(t *testing.T) {
	f := newFakeKernel()
	k := f.kernel()
	k.members = func(pgid int) ([]Process, error) {
		f.stranger()
		return f.group(pgid), nil
	}
	_, err := terminateRecorded(context.Background(), recordedLeader, forced, k)
	if !errors.Is(err, ErrProofLost) || len(f.sent) != 0 {
		t.Fatalf("sent %v, err %v", f.sent, err)
	}
}

// A SIGKILL that fails ends the call with its error: it is no leak, which would
// be recorded as done.
func TestASIGKILLThatFailsIsNoLeak(t *testing.T) {
	f := newFakeKernel()
	k := f.kernel()
	k.kill = func(pid int, sig syscall.Signal) error {
		if sig == syscall.SIGKILL {
			f.killErr = syscall.EPERM
		}
		return f.kill(pid, sig)
	}
	_, err := terminateRecorded(context.Background(), recordedLeader, forced, k)
	var leak *LeakError
	if !errors.Is(err, fs.ErrPermission) || errors.As(err, &leak) || !slices.Equal(f.sent, both) {
		t.Fatalf("sent %v, err %v", f.sent, err)
	}
}

func TestRecordedGroupsThatAreNeverSignalled(t *testing.T) {
	for name, pgid := range map[string]int{"init": 1, "zero": 0, "own group": 50, "parent's group": 60} {
		f := newFakeKernel()
		f.put(member(pgid, 7, pgid))
		if _, err := terminateRecorded(context.Background(), Identity{PID: pgid, Start: 7}, forced, f.kernel()); !errors.Is(err, ErrRefused) || len(f.sent) != 0 {
			t.Errorf("%s: sent %v, err %v", name, f.sent, err)
		}
	}
	f := newFakeKernel()
	k := f.kernel()
	k.refused = func() ([]int, error) { return nil, errors.New("unreadable") }
	if _, err := terminateRecorded(context.Background(), recordedLeader, forced, k); !errors.Is(err, ErrRefused) || len(f.sent) != 0 {
		t.Errorf("unreadable groups: sent %v, err %v", f.sent, err)
	}
}

func TestCommandGroupsNamesThisProcessAndItsParent(t *testing.T) {
	groups, err := commandGroups()
	if err != nil || len(groups) == 0 || groups[0] != syscall.Getpgrp() {
		t.Fatal(groups, err)
	}
	if parent, err := syscall.Getpgid(syscall.Getppid()); err == nil && !slices.Contains(groups, parent) {
		t.Fatalf("%v lacks the parent's group %d", groups, parent)
	}
}
