//go:build linux

package proctree

import (
	"context"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/testenv"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The "exit-main-thread" helper ignores SIGTERM and then ends only its main
// thread, as pthread_exit does: /proc/<pid>/stat reads Z while the runtime's
// other threads keep the process running (#278). It must run in init: package
// initialization is the only Go code guaranteed to run on the main thread
// (runtime.main locks it there), and the main thread's id equals the pid.
// SYS_EXIT, unlike SYS_EXIT_GROUP, ends the calling thread only.
func init() {
	args := helperArgs()
	if os.Getenv(helperEnv) != "1" || len(args) == 0 || args[0] != "exit-main-thread" {
		return
	}
	signal.Ignore(syscall.SIGTERM)
	fmt.Printf("ready %d\n", os.Getpid())
	syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
}

// waitMainThreadExited polls (bounded) until the main thread of pid is a
// zombie, then checks that another thread still runs: the fixture of #278.
func waitMainThreadExited(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !mainThreadZombie(pid) {
		if time.Now().After(deadline) {
			t.Fatal("the helper's main thread never exited")
		}
		time.Sleep(5 * time.Millisecond)
	}
	states := taskStates(t, pid)
	for _, state := range states {
		if state != "Z" {
			return
		}
	}
	t.Fatalf("fixture has no running thread left: task states %v", states)
}

func mainThreadZombie(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return err == nil && statZombie(string(data))
}

func taskStates(t *testing.T, pid int) []string {
	t.Helper()
	paths, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		stat := string(data)
		if fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:]); len(fields) > 0 {
			states = append(states, fields[0])
		}
	}
	return states
}

// roadmap: F3.4-AC1
func TestTerminateKillsAProcessWhoseMainThreadExited(t *testing.T) {
	tree, r := startHelper(t, "exit-main-thread")
	pid := readReadyPID(t, r)
	// On failure the process would outlive the test and tree.Wait would block
	// in cleanup: kill it through the tree's own handle (never a bare pid).
	t.Cleanup(func() { _ = tree.cmd.Process.Kill() })
	waitMainThreadExited(t, pid)
	if members, err := GroupMembers(tree.pgid); err != nil || len(members) != 1 || !members[0].Live {
		t.Fatalf("members = %+v, %v; a process with a running thread is a live member", members, err)
	}
	out, err := tree.Terminate(context.Background(), Policy{Grace: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if out.Method != MethodForced {
		t.Fatalf("outcome = %+v; want forced: the process ignores SIGTERM and only its main thread exited", out)
	}
	waited := make(chan error, 1)
	go func() { waited <- tree.Wait() }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("the leader was not reaped after a forced termination")
	}
	if testenv.ProcessAlive(pid) {
		t.Fatalf("process %d survived termination", pid)
	}
}
