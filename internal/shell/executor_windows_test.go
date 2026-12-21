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
	dir := t.TempDir()
	pidFile, ready := filepath.Join(dir, "grandchild.pid"), filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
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
	defer func() { _ = syscall.CloseHandle(grandchild) }()
	cancel()
	select {
	case err := <-done:
		var executionErr *ExecutionError
		if !errors.As(err, &executionErr) || executionErr.Kind != FailureCanceled {
			t.Fatalf("cancellation = %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("execute did not return after cancellation")
	}
	if ev, err := syscall.WaitForSingleObject(grandchild, 1000); err != nil || ev != syscall.WAIT_OBJECT_0 {
		t.Fatalf("grandchild %d survived cancellation (wait=%d, err=%v)", pid, ev, err)
	}
}
