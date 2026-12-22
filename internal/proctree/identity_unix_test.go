//go:build linux || darwin

package proctree

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"syscall"
	"testing"
)

func init() {
	// exec-hold: report ready, wait for a line on stdin, then become "hold" in
	// the same process.
	extraModes["exec-hold"] = func([]string) {
		fmt.Printf("ready %d\n", os.Getpid())
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			os.Exit(91)
		}
		next := helperCmd("hold")
		if err := syscall.Exec(next.Path, next.Args, next.Env); err != nil {
			os.Exit(92)
		}
	}
	extraModes["report-host"] = func([]string) {
		host, err := ReadHost()
		fmt.Printf("%+v %v\n", host, err)
		os.Exit(0)
	}
}

func mustRead(t *testing.T, pid int) Process {
	t.Helper()
	process, err := ReadProcess(pid)
	if err != nil {
		t.Fatalf("ReadProcess(%d): %v", pid, err)
	}
	return process
}

func TestIdentityIsStableAcrossExec(t *testing.T) {
	stdin, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer release.Close()
	cmd := helperCmd("exec-hold")
	cmd.Stdin = stdin
	_, r := startCmd(t, cmd, nil)
	pid := readReadyPID(t, r)
	before := mustRead(t, pid)
	if before.PID != pid || before.Group != pid || !before.Live {
		t.Fatalf("process = %+v; want a live leader %d of its own group", before, pid)
	}
	if _, err := release.WriteString("go\n"); err != nil {
		t.Fatal(err)
	}
	if again := readReadyPID(t, r); again != pid {
		t.Fatalf("exec changed the pid from %d to %d", pid, again)
	}
	if after := mustRead(t, pid); after != before {
		t.Fatalf("after exec %+v; want %+v", after, before)
	}
}

func TestStartTimesFollowTheOrderOfStarts(t *testing.T) {
	_, r := startHelper(t, "hold")
	child, parent := mustRead(t, readReadyPID(t, r)), mustRead(t, os.Getpid())
	if parent.Start == 0 || child.Start < parent.Start {
		t.Fatalf("start times: parent %d, child %d; want the parent not later", parent.Start, child.Start)
	}
}

func TestHostIsTheSameForAnotherProcessOfThisMachine(t *testing.T) {
	host, err := ReadHost()
	if err != nil || host.BootID == "" {
		t.Fatalf("ReadHost = %+v, %v", host, err)
	}
	_, r := startHelper(t, "report-host")
	if got, want := readLine(t, r), fmt.Sprintf("%+v <nil>", host); got != want {
		t.Fatalf("child host %q; want %q", got, want)
	}
}

func TestAReapedProcessIsNoProcessAndItsGroupHasNoMember(t *testing.T) {
	recorder := &fakeRecorder{}
	tree, _ := startRecorded(t, recorder, "exit")
	tree.Wait()
	id := recorder.only(t, "starting", "started")
	// Its pid may already belong to a stranger, whose start time differs.
	process, err := ReadProcess(id.PID)
	if !errors.Is(err, ErrNoProcess) && (err != nil || process.Identity == id) {
		t.Fatalf("ReadProcess of a reaped child = %+v, %v; want ErrNoProcess", process, err)
	}
	members, err := GroupMembers(id.PID)
	if err != nil || slices.ContainsFunc(members, func(p Process) bool { return p.Identity == id }) {
		t.Fatalf("GroupMembers of an ended group = %+v, %v; want none of ours", members, err)
	}
}

func TestReadersRefuseIDsThatNameMoreThanOneProcess(t *testing.T) {
	for _, pid := range []int{0, -1, -5} {
		if process, err := ReadProcess(pid); err == nil || errors.Is(err, ErrNoProcess) {
			t.Errorf("ReadProcess(%d) = %+v, %v; want a refusal", pid, process, err)
		}
	}
	for _, pgid := range []int{1, 0, -1} {
		if members, err := GroupMembers(pgid); err == nil {
			t.Errorf("GroupMembers(%d) = %v; want a refusal", pgid, members)
		}
	}
}

// A process that is not listed but answers to the kernel is hidden, not gone.
func TestAnUnlistedLiveProcessIsNotReportedAsGone(t *testing.T) {
	_, r := startHelper(t, "hold")
	pid := readReadyPID(t, r)
	if err := confirmNoProcess(pid); err == nil || errors.Is(err, ErrNoProcess) {
		t.Errorf("confirmNoProcess of a live process = %v; want an error other than ErrNoProcess", err)
	}
	if err := confirmNoGroup(pid); err == nil {
		t.Error("confirmNoGroup accepted a live group")
	}
}

func TestGroupMembersListsTheLeaderAndItsDescendants(t *testing.T) {
	_, r := startHelper(t, "spawn")
	leader, child := readPIDs(t, r)
	members, err := GroupMembers(leader)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]Process{}
	for _, member := range members {
		got[member.PID] = member
	}
	if len(members) != 2 || got[leader] != mustRead(t, leader) || got[child] != mustRead(t, child) {
		t.Fatalf("members = %+v; want leader %d and child %d as ReadProcess sees them", members, leader, child)
	}
	if !got[child].Live || got[child].Group != leader {
		t.Fatalf("child = %+v; want a live member of group %d", got[child], leader)
	}
}
