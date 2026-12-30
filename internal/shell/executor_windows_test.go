//go:build windows

package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

const (
	synchronize         = 0x00100000
	processQueryLimited = 0x1000
)

// roadmap: F3.4a-AC1
func TestExecuteCancellationKillsGrandchildOnWindows(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requireWindowsTreeStopped(ctx, t, cancel, context.Canceled)
}

// roadmap: F3.4a-AC9
func TestExecuteDeadlineKillsGrandchildOnWindows(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	requireWindowsTreeStopped(ctx, t, func() { <-ctx.Done() }, context.DeadlineExceeded)
}

func requireWindowsTreeStopped(ctx context.Context, t *testing.T, stop func(), cause error) {
	t.Helper()
	dir := t.TempDir()
	pidFile, ready := filepath.Join(dir, "grandchild.pid"), filepath.Join(dir, "ready")
	done := make(chan error, 1)
	go func() {
		_, err := (Executor{}).Execute(ctx, "worker", helperNode("spawn-tree", pidFile, ready), nil)
		done <- err
	}()
	deadline := time.After(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("tree ended before cancellation: %v", err)
		case <-deadline:
			t.Fatal("process tree did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	grandchild := openGrandchild(t, pidFile)
	if err := ctx.Err(); err != nil {
		t.Fatalf("context ended before grandchild was ready: %v", err)
	}
	stop()
	select {
	case err := <-done:
		var executionErr *ExecutionError
		if !errors.As(err, &executionErr) || executionErr.Kind != FailureCanceled || !errors.Is(err, cause) {
			t.Fatalf("execution error = %v, want cancellation caused by %v", err, cause)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("execute did not return after cancellation")
	}
	if event, err := syscall.WaitForSingleObject(grandchild, 1000); err != nil || event != syscall.WAIT_OBJECT_0 {
		t.Fatalf("grandchild survived cancellation (wait=%d, err=%v)", event, err)
	}
}

func openGrandchild(t *testing.T, pidFile string) syscall.Handle {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	// A handle, not the pid, proves the same process is gone: a recycled pid
	// cannot be mistaken for it.
	grandchild, err := syscall.OpenProcess(synchronize|processQueryLimited, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	t.Cleanup(func() {
		if err := syscall.CloseHandle(grandchild); err != nil {
			t.Errorf("close grandchild handle: %v", err)
		}
	})
	return grandchild
}
