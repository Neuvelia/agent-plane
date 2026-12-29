//go:build darwin || linux

package adaptertest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// OwnedChildFixture describes a CLI adapter for CheckOwnedChildCleanup.
type OwnedChildFixture struct {
	// New returns the adapter under test running a fake CLI whose shell script
	// is body, and a fresh workspace for it. It runs on the test goroutine.
	New func(t *testing.T, body string) (agent.AgentAdapter, string)
	// Finish is the script tail that makes the fake CLI exit successfully.
	Finish string
}

// grandchild starts a TERM-ignoring background process that records its PID
// and signals readiness through the READY FIFO.
const grandchild = `/bin/sh -c 'trap "" TERM; echo $$ >"$PID_FILE"; printf ready >"$READY"; while :; do /bin/sleep 1; done' &
`

// CheckOwnedChildCleanup proves that a CLI adapter owns its child's process
// tree: whether the run is cancelled while the CLI waits or the CLI exits
// normally, a TERM-ignoring grandchild is gone (or a zombie) once Execute
// returns, and Execute returns within a bound. The fake CLI receives READY and
// PID_FILE through environment_refs.
func CheckOwnedChildCleanup(t *testing.T, fixture OwnedChildFixture) {
	t.Helper()
	t.Run("true", func(t *testing.T) { checkOwnedChild(t, fixture, true) })
	t.Run("false", func(t *testing.T) { checkOwnedChild(t, fixture, false) })
}

func checkOwnedChild(t *testing.T, fixture OwnedChildFixture, cancelRun bool) {
	scratch := t.TempDir()
	fifo := filepath.Join(scratch, "ready")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("READY", fifo)
	t.Setenv("PID_FILE", filepath.Join(scratch, "pid"))
	body := grandchild + fixture.Finish
	if cancelRun {
		body = grandchild + "wait\n"
	}
	adapter, workspace := fixture.New(t, body)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ready := waitReady(fifo)
	done := make(chan error, 1)
	go func() {
		_, err := adapter.Execute(ctx, agent.AgentExecutionInput{Workspace: workspace, Task: "work", EnvironmentRefs: []string{"READY", "PID_FILE"}})
		done <- err
	}()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("child readiness timed out")
	}
	if cancelRun {
		cancel()
	}
	checkExecuteResult(t, done, cancelRun)
	if err := childGone(readPID(t, filepath.Join(scratch, "pid"))); err != nil {
		t.Fatal(err)
	}
}

// waitReady reads the readiness FIFO on its own goroutine; opening it blocks
// until the grandchild writes. If it never writes, the goroutine stays blocked
// until the test binary exits; the caller bounds its own wait by ctx.
func waitReady(fifo string) <-chan error {
	ready := make(chan error, 1)
	go func() {
		file, err := os.Open(fifo)
		if err == nil {
			_, err = file.Read(make([]byte, 5))
			err = errors.Join(err, file.Close())
		}
		ready <- err
	}()
	return ready
}

func checkExecuteResult(t *testing.T, done <-chan error, cancelRun bool) {
	t.Helper()
	select {
	case err := <-done:
		if cancelRun && !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel=%v", err)
		}
		if !cancelRun && err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown exceeded bound")
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// childGone accepts a vanished process or a zombie awaiting reaping; a zombie
// cannot execute.
func childGone(pid int) error {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return nil
	}
	out, queryErr := exec.Command("/bin/ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if queryErr == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
		return nil
	}
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return errors.New("owned child still running")
}
