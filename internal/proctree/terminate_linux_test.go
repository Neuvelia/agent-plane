//go:build linux

package proctree

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeGroupTree owns the group 10 of the fake procfs root. The kernel says that
// the group exists; onSignal sees the signals, and nothing real is signalled.
func fakeGroupTree(root string, onSignal func(syscall.Signal)) (*Tree, *[]syscall.Signal) {
	tree := unreapedTree(10)
	tree.cmd = &exec.Cmd{}
	tree.onlyZombies = func(pgid int) bool { return onlyZombiesIn(root, pgid) }
	tree.noneListed = func(pgid int) bool { return noneListedIn(root, pgid) }
	tree.readProcess = func(pid int) (Process, error) { return readProcess(root, pid) }
	sent := recordSignals(tree, func(_ int, sig syscall.Signal) error {
		if sig != 0 && onSignal != nil {
			onSignal(sig)
		}
		return nil
	})
	return tree, sent
}

var (
	noSignal    []syscall.Signal
	termAndKill = []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}
)

// A member that is listed as alive has a successor under way and is a zombie when
// it is read. The successor is in no first listing and dies only by SIGKILL.
//
// roadmap: F3.4-AC1
func TestTerminateSeesAMemberThatAppearsBetweenListingAndReading(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	raceMember(t, root, func(scan int) {
		if scan == 1 {
			writeStats(t, root, map[string]string{"11": fakeStat("sh", 10, "6")})
		}
	})
	tree, sent := fakeGroupTree(root, func(sig syscall.Signal) {
		if sig == syscall.SIGKILL {
			if err := os.RemoveAll(filepath.Join(root, "11")); err != nil {
				t.Error(err)
			}
		}
	})
	out, err := tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
	if err != nil || out.Method != MethodForced || !slices.Equal(*sent, termAndKill) {
		t.Fatalf("Terminate = %+v, %v, signals %v; want forced after both signals", out, err, *sent)
	}
}

// roadmap: F3.4-AC1
func TestTerminateNeedsProofThatTheGroupIsEmpty(t *testing.T) {
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	live := fakeStat("sh", 10, "6")
	tests := []struct {
		name     string
		self     int
		mount    string
		other    string // stat of process 11; empty: there is none
		want     Method
		wantLeak bool
		signals  []syscall.Signal
	}{
		{name: "only zombies", want: MethodAlreadyExited, signals: noSignal},
		{name: "forks cannot be ruled out", mount: emulatedLoadavg, want: MethodGraceful, signals: termAndKill},
		{name: "a member survives", other: live, want: MethodForced, wantLeak: true, signals: termAndKill},
		{name: "a member survives and forks cannot be ruled out", mount: emulatedLoadavg, other: live,
			want: MethodForced, wantLeak: true, signals: termAndKill},
		{name: "a process cannot be read", other: unreadableStat, want: MethodForced, wantLeak: true, signals: termAndKill},
		{name: "processes may be hidden", mount: hidingProcMount, want: MethodForced, wantLeak: true, signals: termAndKill},
		{name: "another namespace", self: os.Getpid() + 1, want: MethodForced, wantLeak: true, signals: termAndKill},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stats := map[string]string{"10": zombie}
			if tt.other != "" {
				stats["11"] = tt.other
			}
			root := fakeProc(t, cmp.Or(tt.self, os.Getpid()), cmp.Or(tt.mount, plainProcMount), stats)
			writeTasks(t, filepath.Join(root, "10"), map[string]string{"10": zombie})
			tree, sent := fakeGroupTree(root, nil)
			out, err := tree.Terminate(context.Background(), Policy{Grace: 10 * time.Millisecond})
			var leak *LeakError
			if errors.As(err, &leak) != tt.wantLeak || (err != nil) != tt.wantLeak || (out.Leaked > 0) != tt.wantLeak {
				t.Fatalf("Terminate = %+v, %v; want a leak: %v", out, err, tt.wantLeak)
			}
			if out.Method != tt.want || !slices.Equal(*sent, tt.signals) {
				t.Fatalf("Terminate = %+v, signals %v; want %s after %v", out, *sent, tt.want, tt.signals)
			}
		})
	}
}

// Every scan meets a new process of some other program, so the listing alone is
// never proof. That must neither use up the grace, nor end as a leak, nor count as
// a forced stop.
func TestTerminateOfZombiesIsNoLeakWhileOtherProgramsFork(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	raceMember(t, root, func(scan int) { writeLoadavg(t, root, strconv.Itoa(100+scan)) })
	tree, sent := fakeGroupTree(root, nil)
	out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
	if err != nil || out.Method != MethodGraceful || !slices.Equal(*sent, termAndKill) {
		t.Fatalf("Terminate = %+v, %v, signals %v; want graceful without a leak", out, err, *sent)
	}
	if out.Elapsed >= testGrace {
		t.Fatalf("Terminate waited out the grace of %s for a group without a live member", testGrace)
	}
}

// The group ends, and its number may be reused, while it is being listed.
func TestAGroupThatEndsDuringTheListingIsNotSignalled(t *testing.T) {
	tree := unreapedTree(10)
	tree.cmd = &exec.Cmd{}
	ended := false
	tree.noneListed = func(int) bool { ended = true; return false }
	sent := recordSignals(tree, func(int, syscall.Signal) error {
		if ended {
			return syscall.ESRCH
		}
		return nil
	})
	if _, err := tree.Terminate(context.Background(), Policy{Grace: testGrace}); err != nil || len(*sent) != 0 {
		t.Fatalf("Terminate = %v, signals %v; want none", err, *sent)
	}
}

// Reading a large process table takes long; a signal must not wait for it. The
// deadline is only a hang guard.
func TestSignalsDoNotWaitForAConcurrentEmpty(t *testing.T) {
	tree, r := startHelper(t, "exit-on-term")
	readReadyPID(t, r)
	scanning, release := make(chan struct{}), make(chan struct{})
	tree.noneListed = func(int) bool { return false } // so only Empty calls onlyZombies
	tree.onlyZombies = func(int) bool { close(scanning); <-release; return false }
	empty := make(chan bool, 1)
	go func() { empty <- tree.Empty() }()
	<-scanning
	terminated := make(chan error, 1)
	go func() {
		_, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
		terminated <- err
	}()
	select {
	case err := <-terminated:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(testGrace):
		t.Error("Terminate waited for the listing of Empty")
	}
	close(release)
	<-empty
}

// zombieTree owns a group that consists of one zombie, on a host where forks
// cannot be ruled out: only the rule for after SIGKILL can call it gone.
func zombieTree(t *testing.T) *Tree {
	t.Helper()
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	root := fakeProc(t, os.Getpid(), emulatedLoadavg, map[string]string{"10": zombie})
	writeTasks(t, filepath.Join(root, "10"), map[string]string{"10": zombie})
	tree, _ := fakeGroupTree(root, nil)
	return tree
}

// The rule for after SIGKILL misses members that we may not signal, so the
// owned-process record must not end on it (ADR-0083).
func TestSuccessAfterSIGKILLDoesNotEndTheRecord(t *testing.T) {
	recorder := &fakeRecorder{}
	tree := zombieTree(t)
	tree.record.starting(recorder)
	if out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace}); err != nil {
		t.Fatalf("fixture: Terminate = %+v, %v; want success", out, err)
	}
	if tree.Empty() {
		t.Error("Empty relied on what Terminate concluded after SIGKILL")
	}
	recorder.only(t, "starting")
}

// A SIGKILL that was not delivered stops no fork, so the listing proves nothing.
func TestAFailedSIGKILLIsNoProof(t *testing.T) {
	tree := zombieTree(t)
	recordSignals(tree, func(_ int, sig syscall.Signal) error {
		if sig == syscall.SIGKILL {
			return syscall.EPERM
		}
		return nil
	})
	out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
	var leak *LeakError
	if !errors.As(err, &leak) || !errors.Is(err, syscall.EPERM) || out.Leaked < 1 {
		t.Fatalf("Terminate = %+v, %v; want a leak and the reason", out, err)
	}
}

// roadmap: F3.4-AC1
func TestLeaderEndedNeedsProof(t *testing.T) {
	zombie := strings.Replace(fakeStat("sh", 10, "5"), ") S ", ") Z ", 1)
	live := fakeStat("sh", 10, "6")
	elsewhere := fakeStat("sh", 12, "5")
	tests := []struct {
		name  string
		self  int
		mount string
		stats map[string]string
		task  string // stat of a second thread of the leader; empty: there is none
		want  bool
	}{
		{name: "leader is a zombie", stats: map[string]string{"10": zombie}, want: true},
		{name: "leader is a zombie, forks cannot be ruled out", mount: emulatedLoadavg,
			stats: map[string]string{"10": zombie}, want: true},
		{name: "leader runs", stats: map[string]string{"10": live}},
		{name: "only the main thread ended", stats: map[string]string{"10": zombie}, task: live},
		{name: "a descendant runs", stats: map[string]string{"10": zombie, "11": live}},
		{name: "leader runs in another group", mount: emulatedLoadavg,
			stats: map[string]string{"10": elsewhere, "11": zombie}},
		{name: "a process cannot be read", stats: map[string]string{"10": zombie, "11": unreadableStat}},
		{name: "processes may be hidden", mount: hidingProcMount, stats: map[string]string{"10": zombie}},
		{name: "another namespace", self: os.Getpid() + 1, stats: map[string]string{"10": zombie}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := fakeProc(t, cmp.Or(tt.self, os.Getpid()), cmp.Or(tt.mount, plainProcMount), tt.stats)
			for pid := range tt.stats {
				writeTasks(t, filepath.Join(root, pid), map[string]string{pid: zombie})
			}
			if tt.task != "" {
				writeTasks(t, filepath.Join(root, "10"), map[string]string{"19": tt.task})
			}
			tree, _ := fakeGroupTree(root, nil)
			out, _ := tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
			if out.LeaderEnded != tt.want {
				t.Fatalf("Terminate = %+v; want LeaderEnded %v", out, tt.want)
			}
		})
	}
}

// Wait is still draining the output, so only the kernel knows that the leader was
// reaped.
func TestAReapedLeaderHasEnded(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if !unreapedTree(cmd.Process.Pid).leaderEnded() {
		t.Fatal("a leader without a process must count as ended")
	}
}

// No listing shows the member until SIGKILL was sent, so SIGKILL did stop it.
func TestAMemberSeenAfterSIGKILLMakesTheStopForced(t *testing.T) {
	tree := unreapedTree(10)
	tree.cmd = &exec.Cmd{}
	killed, looks := false, 0
	recordSignals(tree, func(_ int, sig syscall.Signal) error {
		killed = killed || sig == syscall.SIGKILL
		return nil
	})
	tree.onlyZombies = func(int) bool { return false }
	tree.noneListed = func(int) bool {
		if killed {
			looks++
		}
		return looks != 1
	}
	out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
	if err != nil || out.Method != MethodForced {
		t.Fatalf("Terminate = %+v, %v; want forced", out, err)
	}
}

func TestNoLiveMemberMustStayUnseenForTheWholeBound(t *testing.T) {
	clock := time.Unix(1, 0) // not the zero time, which patiently takes for "not started"
	var state groupState
	look := patiently(func() groupState { return state }, func() time.Time { return clock })
	for i, step := range []struct {
		after       time.Duration
		state, want groupState
	}{
		{state: noneSeen, want: maybeLive},
		{after: unseenBound - 1, state: noneSeen, want: maybeLive},
		{state: maybeLive, want: maybeLive},
		{after: 1, state: noneSeen, want: maybeLive}, // counts from here again
		{after: unseenBound - 1, state: noneSeen, want: maybeLive},
		{after: 1, state: noneSeen, want: noneSeen},
		{state: provenGone, want: provenGone},
	} {
		clock, state = clock.Add(step.after), step.state
		if got := look(); got != step.want {
			t.Fatalf("step %d: %v; want %v", i, got, step.want)
		}
	}
}

func TestNoneListedSeesTheChildOfAForkUnderWay(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	raceMember(t, root, func(scan int) {
		if scan == 1 {
			writeStats(t, root, map[string]string{"11": fakeStat("sh", 10, "6")})
		}
	})
	if noneListedIn(root, 10) {
		t.Fatal("the live child 11 appeared after the first listing and was missed")
	}
}

func TestAGroupWithoutAListedMemberIsAskedOfTheKernel(t *testing.T) {
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	tree, r := startHelper(t, "hold")
	readReadyPID(t, r)
	if noneListedIn(root, tree.pgid) {
		t.Error("the group exists, so the listing lacks its member")
	}
	ended, _ := startHelper(t, "exit")
	ended.Wait()
	if !noneListedIn(root, ended.pgid) {
		t.Error("a group that the kernel does not know has no member")
	}
}

// heldOpen reports whether some process still has the write end of r. A process
// closes it before it becomes a zombie.
func heldOpen(t *testing.T, r *os.File) bool {
	t.Helper()
	conn, err := r.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	var readErr error
	if err := conn.Read(func(fd uintptr) bool {
		n, readErr = syscall.Read(int(fd), make([]byte, 1))
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if errors.Is(readErr, syscall.EAGAIN) {
		return true
	}
	if n != 0 || readErr != nil {
		t.Fatalf("read = %d, %v; want end of file or nothing to read", n, readErr)
	}
	return false
}

// terminateForking runs script, whose processes all inherit a pipe, and reports
// whether one of them outlives a Terminate that reports success.
func terminateForking(t *testing.T, script string) (survived bool) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdout = w
	tree, err := Start(cmd)
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	waitErr := tree.Wait()
	_, termErr := tree.Terminate(context.Background(), Policy{Grace: testGrace})
	if survived = heldOpen(t, r); survived {
		// The survivor holds the group id, so this reaches only our group.
		_ = syscall.Kill(-tree.pgid, syscall.SIGKILL)
	}
	if waitErr != nil || termErr != nil {
		t.Fatalf("Wait %v, Terminate %v", waitErr, termErr)
	}
	return survived
}

// Real groups that hand over to a new process while Terminate looks. Every
// script ends by itself, even if the test is killed.
//
// roadmap: F3.4-AC1
func TestTerminateLeavesNoMemberOfAForkingGroup(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		rounds       int
	}{
		{name: "daemon by double fork", script: "(sleep 30 &) &", rounds: 100},
		{name: "chain of forks", script: "r() { [ $1 -eq 0 ] || (r $(($1 - 1)) &); }; r 60", rounds: 10},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wrong := 0
			for range tt.rounds {
				if terminateForking(t, tt.script) {
					wrong++
				}
			}
			if wrong > 0 {
				t.Fatalf("a member ran on after Terminate in %d of %d rounds", wrong, tt.rounds)
			}
		})
	}
}
