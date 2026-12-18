//go:build windows

package codex

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
	"agentplane/internal/proctree"
)

const fakeCLIEnv = "AGENTPLANE_CODEX_FAKE_CLI"

// TestFakeCLIHelper is the re-executed test binary that stands in for the Codex
// CLI. Without the environment variable it is an ordinary no-op test.
func TestFakeCLIHelper(_ *testing.T) {
	switch os.Getenv(fakeCLIEnv) {
	case "":
		return
	case "leader-holds":
		os.Exit(runFakeLeader(false))
	case "leader-exits":
		os.Exit(runFakeLeader(true))
	case "grandchild":
		fmt.Printf("grandchild %d\n", os.Getpid())
		fmt.Fprintln(os.Stderr, "ready")
		time.Sleep(time.Hour) // held until the tree is killed
	}
	os.Exit(2)
}

// runFakeLeader starts a grandchild that inherits stdout, waits until it is
// ready, then either exits (a successful leader with an inherited pipe) or holds.
func runFakeLeader(exit bool) int {
	child := exec.Command(os.Args[0], "-test.run=^TestFakeCLIHelper$")
	child.Env = append(os.Environ(), fakeCLIEnv+"=grandchild")
	child.Stdout = os.Stdout
	ready, err := child.StderrPipe()
	if err != nil || child.Start() != nil {
		return 3
	}
	if _, err := bufio.NewReader(ready).ReadString('\n'); err != nil {
		return 4
	}
	if exit {
		return 0
	}
	time.Sleep(time.Hour) // held until the tree is killed
	return 0
}

// pidWatcher is the fake CLI's stdout; it reports the grandchild PID once seen.
type pidWatcher struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	once sync.Once
	pid  chan int
}

func newPIDWatcher() *pidWatcher { return &pidWatcher{pid: make(chan int, 1)} }

func (w *pidWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	line, ok := strings.CutPrefix(w.buf.String(), "grandchild ")
	if ok && strings.Contains(line, "\n") {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
			w.once.Do(func() { w.pid <- pid })
		}
	}
	return len(p), nil
}

func fakeSpec(mode string, out *pidWatcher, policy proctree.Policy) cliproc.Spec {
	env := []string{fakeCLIEnv + "=" + mode, "SystemRoot=" + os.Getenv("SystemRoot")}
	return cliproc.Spec{Binary: os.Args[0], Args: []string{"-test.run=^TestFakeCLIHelper$"}, Env: env, Stdout: out, Policy: policy}
}

func awaitPID(t *testing.T, w *pidWatcher) int {
	t.Helper()
	select {
	case pid := <-w.pid:
		return pid
	case <-time.After(20 * time.Second):
		t.Fatal("grandchild did not report readiness")
		return 0
	}
}

// requireGone fails unless the process has ended within the bound.
func requireGone(t *testing.T, pid int) {
	t.Helper()
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // no such process
	}
	defer syscall.CloseHandle(h)
	if ev, _ := syscall.WaitForSingleObject(h, 5000); ev != syscall.WAIT_OBJECT_0 {
		t.Fatalf("process %d survived", pid)
	}
}

// runCancelled runs the holding fake CLI, ends the context with end (when not nil) once the grandchild
// is ready, and returns the error and the grandchild PID.
func runCancelled(ctx context.Context, t *testing.T, end context.CancelFunc) (int, error) {
	t.Helper()
	out := newPIDWatcher()
	done := make(chan error, 1)
	go func() { done <- runProcess(ctx, fakeSpec("leader-holds", out, proctree.Policy{})) }()
	pid := awaitPID(t, out)
	if end != nil {
		end()
	}
	select {
	case err := <-done:
		return pid, err
	case <-time.After(30 * time.Second):
		t.Fatal("runProcess did not return")
		return pid, nil
	}
}

// roadmap: F3.4a-AC6
func TestWindowsCodexFakeCLINoProcessLeftAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pid, err := runCancelled(ctx, t, cancel)
	var typed *agent.ExecutionError
	if !errors.Is(err, context.Canceled) || !errors.As(err, &typed) || typed.DiagnosticCode() != "codex_cancelled" {
		t.Fatalf("want typed codex_cancelled, got %v", err)
	}
	if typed.Termination == nil || typed.Termination.Method == proctree.MethodAlreadyExited {
		t.Fatalf("termination=%+v", typed.Termination)
	}
	requireGone(t, pid)
}

func TestWindowsCodexTimeoutLeavesNoProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pid, err := runCancelled(ctx, t, nil)
	var typed *agent.ExecutionError
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &typed) || typed.DiagnosticCode() != "codex_cancelled" {
		t.Fatalf("want typed codex_cancelled for the deadline, got %v", err)
	}
	requireGone(t, pid)
}

func TestWindowsCodexSuccessfulLeaderWithInheritedPipeIsBounded(t *testing.T) {
	out := newPIDWatcher()
	started := time.Now()
	err := runProcess(context.Background(), fakeSpec("leader-exits", out, proctree.Policy{}))
	if err != nil {
		t.Fatalf("a successful leader must succeed even with an inherited pipe: %v", err)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Fatalf("run was not bounded: %v", took)
	}
	requireGone(t, awaitPID(t, out))
}
