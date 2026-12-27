//go:build linux || darwin

package proctree

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"testing"
)

func init() {
	// echo-deaf ignores SIGTERM and answers every line until its input ends, which
	// it does when the test binary ends.
	extraModes["echo-deaf"] = func([]string) {
		ignoreTERM()
		fmt.Printf("ready %d\n", syscall.Getpid())
		echoLines()
	}
}

func ignoreTERM() { signal.Ignore(syscall.SIGTERM) }

func echoLines() {
	_, _ = io.Copy(os.Stdout, os.Stdin)
	os.Exit(0)
}

// startRecordedHelper starts a helper that leads its own group and returns it as
// a record would name it. It is reaped as it ends, as an orphan's parent would.
func startRecordedHelper(t *testing.T) (Identity, io.Writer, *bufio.Reader) {
	t.Helper()
	cmd := helperCmd("echo-deaf")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, inErr := cmd.StdinPipe()
	out, outErr := cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	lines := bufio.NewReader(out)
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-ended })
	pid := readReadyPID(t, lines)
	leader := mustRead(t, pid).Identity
	// Wait only after the last read of the pipe: Process.Wait does not close it.
	go func() {
		defer close(ended)
		_, _ = cmd.Process.Wait()
	}()
	return leader, in, lines
}

func TestAFalsifiedStartTimeLeavesTheProcessAnswering(t *testing.T) {
	leader, in, lines := startRecordedHelper(t)
	leader.Start++
	if _, err := TerminateRecorded(context.Background(), leader, forced); !errors.Is(err, ErrProofLost) {
		t.Fatalf("error %v, want proof lost", err)
	}
	if _, err := io.WriteString(in, "still there\n"); err != nil {
		t.Fatal(err)
	}
	if answer, err := lines.ReadString('\n'); err != nil || answer != "still there\n" {
		t.Fatalf("answer %q, %v", answer, err)
	}
}

func TestARecordedHelperThatIgnoresTERMIsKilled(t *testing.T) {
	leader, _, lines := startRecordedHelper(t)
	out, err := TerminateRecorded(context.Background(), leader, forced)
	if err != nil || out.Method != MethodForced {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := lines.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("the helper still holds its pipe: %v", err)
	}
}
