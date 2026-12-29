//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The "exit-main-thread" helper ignores SIGTERM, writes its pid and then ends
// only its main thread (SYS_EXIT, not SYS_EXIT_GROUP), so its other threads
// keep it running (#278). Only package initialization is guaranteed to run on
// the main thread, so the mode is dispatched here and not in TestHelperProcess.
func init() {
	if os.Getenv("TARMIND_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" && len(os.Args) > i+2 && os.Args[i+1] == "exit-main-thread" {
			signal.Ignore(syscall.SIGTERM)
			writeAtomic(os.Args[i+2], strconv.Itoa(os.Getpid()))
			syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
		}
	}
}

// roadmap: F3.4-AC1
func TestExecuteCancellationKillsAProcessWhoseMainThreadExited(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executor := Executor{Policy: proctree.Policy{Grace: 100 * time.Millisecond}}
	done := make(chan error, 1)
	go func() {
		_, err := executor.Execute(ctx, "worker", helperNode("exit-main-thread", pidFile), nil)
		done <- err
	}()
	pid := waitForMainThreadExit(t, pidFile, done)
	// Without the fix Execute never returns; free its goroutine on failure. A
	// passing run has reaped pid, which must then not be signalled.
	t.Cleanup(func() {
		if t.Failed() {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	cancel()
	// grace + proctree's 1 s verify bound + the 1 s output drain, with slack
	select {
	case err := <-done:
		var executionErr *ExecutionError
		if !errors.As(err, &executionErr) || executionErr.Kind != FailureCanceled {
			t.Fatalf("cancellation = %v", err)
		}
		if got := executionErr.ProcessTermination(); got == nil || got.Method != proctree.MethodForced {
			t.Fatalf("termination = %#v; want forced", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("execute did not return after cancelling a process whose main thread exited")
	}
	if processAlive(pid) {
		t.Fatalf("process %d survived cancellation", pid)
	}
}

// waitForMainThreadExit waits (bounded) for the helper's pid and then for its
// main thread to become a zombie while another thread still runs.
func waitForMainThreadExit(t *testing.T, pidFile string, done <-chan error) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if pid, ok := mainThreadExited(pidFile); ok {
			return pid
		}
		select {
		case err := <-done:
			t.Fatalf("process ended before cancellation: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper's main thread never exited")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func mainThreadExited(pidFile string) (int, bool) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		return 0, false
	}
	return pid, taskState(fmt.Sprintf("/proc/%d/stat", pid)) == "Z" && anyTaskRunning(pid)
}

func anyTaskRunning(pid int) bool {
	paths, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/stat", pid))
	for _, path := range paths {
		if state := taskState(path); state != "" && state != "Z" {
			return true
		}
	}
	return false
}

// taskState returns the state field of a /proc stat file, "" if unreadable.
func taskState(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	stat := string(data)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
