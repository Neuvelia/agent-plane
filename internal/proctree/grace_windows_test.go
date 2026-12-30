//go:build windows

package proctree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// roadmap: F3.4a-AC9
func TestWindowsCooperativeChildTerminatesGracefully(t *testing.T) {
	inPrivateConsole(t, checkConsoleTermination)
}

// roadmap: F3.4a-AC9
func TestWindowsIgnoringChildIsForcedAfterGrace(t *testing.T) {
	inPrivateConsole(t, checkForcedTermination)
}

// The runner gets a private console even when CI has none. Its child inherits
// that console and Start gives the child its own process group.
func inPrivateConsole(t *testing.T, check func(*testing.T)) {
	t.Helper()
	if args := helperArgs(); len(args) == 1 && args[0] == "console-runner" {
		check(t)
		return
	}
	const createNewConsole = 0x00000010
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	runner := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "--", "console-runner")
	runner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole, HideWindow: true}
	if output, err := runner.CombinedOutput(); err != nil {
		t.Fatalf("private console runner: %v\n%s", err, output)
	}
}

func checkConsoleTermination(t *testing.T) {
	t.Helper()
	tree, reader := startHelper(t, "exit-on-break")
	leader := processHandle(t, readReadyPID(t, reader))
	out, err := tree.Terminate(t.Context(), Policy{Grace: runnerGrace})
	if err != nil || out.Method != MethodGraceful || out.Leaked != 0 || out.Elapsed > runnerGrace {
		t.Fatalf("Terminate = %+v, %v; want graceful within %v without leaks", out, err, runnerGrace)
	}
	requireExited(t, "cooperative child", leader, verifyBound)
	if err := tree.Wait(); err != nil {
		t.Fatalf("child did not exit cleanly: %v", err)
	}
	if got := readLine(t, reader); got != "received interrupt" {
		t.Fatalf("missing CTRL_BREAK acknowledgement: %q", got)
	}
}

func exitOnBreakMode([]string) {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	fmt.Printf("ready %d\n", os.Getpid())
	<-interrupt
	fmt.Println("received interrupt")
	os.Exit(0)
}

func checkForcedTermination(t *testing.T) {
	t.Helper()
	// Longer than the 500 ms fallback when CTRL_BREAK cannot be sent.
	const grace = time.Second
	tree, reader := startHelper(t, "hold-deaf")
	leader := processHandle(t, readReadyPID(t, reader))
	out, err := tree.Terminate(t.Context(), Policy{Grace: grace})
	if err != nil || out.Method != MethodForced || out.Leaked != 0 || out.Elapsed < grace {
		t.Fatalf("Terminate = %+v, %v; want forced after %v without leaks", out, err, grace)
	}
	requireExited(t, "child ignoring CTRL_BREAK", leader, verifyBound)
}
