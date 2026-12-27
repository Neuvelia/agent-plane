package proctree

import (
	"context"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A live group, one of zombies only and one that is gone, asked together.
func TestListGroupsAnswersEveryKindOfGroup(t *testing.T) {
	live, zombie := groupLeader(t), groupLeader(t)
	if err := syscall.Kill(zombie.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for { // exited, and left unreaped
		err := unix.Waitid(unix.P_PID, zombie.Process.Pid, &unix.Siginfo{}, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			break
		}
		if err != unix.EINTR {
			t.Fatal(err)
		}
	}
	gone := 1 << 30
	got, err := ListGroups(context.Background(), []int{live.Process.Pid, zombie.Process.Pid, gone})
	if err != nil {
		t.Fatal(err)
	}
	if answer := got[live.Process.Pid]; answer.Err != nil || len(answer.Members) != 1 || !anyLive(answer.Members) {
		t.Fatalf("live group: %+v", answer)
	}
	if answer := got[gone]; answer.Err != nil || len(answer.Members) != 0 {
		t.Fatalf("missing group: %+v", answer)
	}
	// Zombies only are proven dead just when no process started meanwhile; with
	// other tests forking, GroupMembers itself may give up.
	if answer := got[zombie.Process.Pid]; answer.Err == nil && (len(answer.Members) != 1 || anyLive(answer.Members)) {
		t.Fatalf("zombie group: %+v", answer)
	}
}

// groupLeader is a child in its own group that runs until it is killed.
func groupLeader(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}
