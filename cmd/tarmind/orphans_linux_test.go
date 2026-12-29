package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The "orphan-main-thread" helper ends only its main thread, so that
// /proc/<pid>/stat reads Z while the process runs on. It must run in init, the
// only Go code guaranteed to run on the main thread (as in internal/proctree).
func init() {
	if os.Getenv(crashHelperEnv) != "orphan-main-thread" {
		return
	}
	signal.Ignore(syscall.SIGTERM)
	fmt.Println("ready")
	syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
}

func runnerStateOf(t *testing.T, pid int) orphans.RunnerState {
	t.Helper()
	host, hostErr := proctree.ReadHost()
	process, err := proctree.ReadProcess(pid)
	if hostErr != nil || err != nil {
		t.Fatal(hostErr, err)
	}
	segment := orphans.Segment{Runner: &orphans.Runner{Version: store.ProcessRecordVersion, PID: pid, Host: (*orphans.Host)(&host), StartTime: &process.Start}}
	reports, err := hostClassifier(store.ProcessRecordVersion).Classify(context.Background(), []orphans.Segment{segment})
	if err != nil {
		t.Fatal(err)
	}
	return reports[0].Runner
}

func TestRealRunnerWithOnlyItsMainThreadExitedIsAlive(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), crashHelperEnv+"=orphan-main-thread")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if _, err := io.ReadFull(out, make([]byte, len("ready\n"))); err != nil {
		t.Fatal(err)
	}
	// Nothing announces the exit of a thread: look until it shows, with a hang guard.
	for deadline := time.Now().Add(30 * time.Second); ; runtime.Gosched() {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", cmd.Process.Pid))
		if err != nil || time.Now().After(deadline) {
			t.Fatal("the main thread did not exit", err)
		}
		if strings.Contains(string(data), ") Z ") {
			break
		}
	}
	if got := runnerStateOf(t, cmd.Process.Pid); got != orphans.RunnerAlive {
		t.Fatalf("runner %s", got)
	}
}

func TestRealZombieRunnerIsOver(t *testing.T) {
	cmd := waitingChild(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Wait until it has exited, but leave it unreaped.
	for {
		err := unix.Waitid(unix.P_PID, cmd.Process.Pid, &unix.Siginfo{}, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			break
		}
		if err != unix.EINTR {
			t.Fatal(err)
		}
	}
	if got := runnerStateOf(t, cmd.Process.Pid); got != orphans.RunnerOver {
		t.Fatalf("runner %s", got)
	}
}
