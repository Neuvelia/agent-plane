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
// a forced stop: SIGKILL only makes the listing conclusive.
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

// runningMembers is the ground truth, read apart from the code under test. X is a
// process that is being reaped.
func runningMembers(pgid int) []string {
	entries, _ := groupStats(procRoot, pgid)
	var running []string
	for _, entry := range entries {
		if state := statFields(entry.stat)[0]; state != "Z" && state != "X" {
			running = append(running, entry.stat)
		}
	}
	return running
}

// Real groups that hand over to a new process while Terminate looks.
//
// roadmap: F3.4-AC1
func TestTerminateLeavesNoMemberOfAForkingGroup(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		rounds       int
	}{
		{name: "daemon by double fork", script: "(sleep 1000 &) &", rounds: 100},
		{name: "endless chain of forks", script: "r() { (r &) ; }; r", rounds: 30},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wrong := 0
			for range tt.rounds {
				tree, err := Start(exec.Command("/bin/sh", "-c", tt.script))
				if err != nil {
					t.Fatal(err)
				}
				waitErr := tree.Wait()
				_, termErr := tree.Terminate(context.Background(), Policy{Grace: testGrace})
				if len(runningMembers(tree.pgid)) > 0 {
					wrong++
					// A member still holds the group id, so this reaches only our group.
					_ = syscall.Kill(-tree.pgid, syscall.SIGKILL)
				}
				if waitErr != nil || termErr != nil {
					t.Fatalf("Wait %v, Terminate %v", waitErr, termErr)
				}
			}
			if wrong > 0 {
				t.Fatalf("a member ran on after Terminate in %d of %d rounds", wrong, tt.rounds)
			}
		})
	}
}
