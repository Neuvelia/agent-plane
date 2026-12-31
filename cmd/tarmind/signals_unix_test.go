//go:build linux || darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The reset after the second signal must keep SIGHUP caught, or a terminal that
// hangs up again would end the process during its shutdown. Without that this
// test binary dies here.
func TestResetKeepsHangupCaught(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("SIGHUP is ignored in this test process")
	}
	signals, reset, stop := notifyInterrupts()
	defer stop()
	reset()
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signals:
	case <-time.After(hangGuard):
		t.Fatal("SIGHUP was not delivered")
	}
}

// heldTreeGraph is a Shell node with a background child and a shell that waits
// on h: both pids are announced, the child's first.
func heldTreeGraph(t *testing.T, h hold) string {
	t.Helper()
	script := "sleep 600 </dev/null >/dev/null 2>&1 & echo $! 1<>'" + h.ready + "'; " + h.script()
	node := "  work:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " + quote(script) + "]}\n    outputs: {}\n"
	return graphFile(t, "schema_version: 0\nid: hangup\ninputs: {}\nnodes:\n"+node+"edges: []\noutputs: {}\n")
}

// signalledRun is the built CLI with a live node tree.
type signalledRun struct {
	command  *exec.Cmd
	children []int
	store    string
}

func startSignalledRun(ctx context.Context, t *testing.T, wrap []string, output []*os.File, flags ...string) (signalledRun, hold) {
	t.Helper()
	tree := newHold(t)
	started := signalledRun{store: t.TempDir()}
	args := append(append(wrap, builtCLI(t), "run", heldTreeGraph(t, tree), "--store-dir", started.store), flags...)
	started.command = exec.CommandContext(ctx, args[0], args[1:]...)
	if output != nil {
		started.command.Stdout, started.command.Stderr = output[0], output[1]
	}
	if err := started.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = started.command.Process.Kill() })
	started.children = []int{tree.await(t, ctx.Done()), tree.await(t, ctx.Done())}
	t.Cleanup(func() {
		for _, pid := range started.children {
			if testenv.ProcessAlive(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return started, tree
}

func (r signalledRun) hangUp(t *testing.T) {
	t.Helper()
	if err := r.command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
}

// assertStopped checks what every hangup must leave behind: exit 130 and no
// process of the node.
func (r signalledRun) assertStopped(t *testing.T) {
	t.Helper()
	if code := exitCodeOf(t, r.command.Wait()); code != exitInterrupted {
		t.Fatalf("exit %d, want %d", code, exitInterrupted)
	}
	for _, pid := range r.children {
		if testenv.ProcessAlive(pid) {
			t.Errorf("process %s is still alive", strconv.Itoa(pid))
		}
	}
}

// assertCancelled is assertStopped with the cancel in the stored log.
func (r signalledRun) assertCancelled(t *testing.T) {
	t.Helper()
	r.assertStopped(t)
	runStore := store.Store{Dir: r.store}
	runs, err := runStore.List()
	if err != nil || len(runs) != 1 {
		t.Fatalf("stored runs: %v %v", runs, err)
	}
	record, err := runStore.Read(runs[0].RunID)
	if err != nil {
		t.Fatal(err)
	}
	facts := reduceDurable(wireOfTyped(t, record.Events))
	if facts.RunStatus != "cancelled" || facts.RunReason != "interrupt" {
		t.Fatalf("stored run %q (%q), want cancelled (interrupt)", facts.RunStatus, facts.RunReason)
	}
	assertDurableOrder(t, facts.Types, true)
}

// roadmap: F3.4-AC1
func TestHangupCancelsTheRunLikeSIGTERM(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("SIGHUP is ignored in this test process")
	}
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	started, _ := startSignalledRun(ctx, t, nil, nil, "--watch")
	started.hangUp(t)
	started.assertCancelled(t)
}

// After a hangup nobody reads the output any more. The shutdown still completes
// and the exit code still says interrupted.
// roadmap: F3.4-AC1
func TestHangupWithDeadOutputStillStopsTheRun(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("SIGHUP is ignored in this test process")
	}
	for name, flags := range map[string][]string{
		"watch": {"--watch"}, "text": nil, "json": {"--json"},
		"resumable watch": {"--watch", "--resumable"}, "resumable text": {"--resumable"}, "resumable json": {"--json", "--resumable"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
			defer cancel()
			var readers, writers []*os.File
			for range 2 {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _, _ = reader.Close(), writer.Close() })
				readers, writers = append(readers, reader), append(writers, writer)
			}
			started, _ := startSignalledRun(ctx, t, nil, writers, flags...)
			for i := range readers {
				if err := writers[i].Close(); err != nil {
					t.Fatal(err)
				}
				if err := readers[i].Close(); err != nil {
					t.Fatal(err)
				}
			}
			started.hangUp(t)
			if !slices.Contains(flags, "--resumable") {
				started.assertCancelled(t)
				return
			}
			started.assertStopped(t)
			s := store.Store{Dir: started.store}
			requireHungUp(t, s, onlyRunID(t, s.Dir), "process_terminated work")
		})
	}
}

// A process started with SIGHUP ignored (nohup) keeps running through a hangup
// and finishes its run.
// roadmap: F3.4-AC1
func TestIgnoredHangupStaysIgnored(t *testing.T) {
	t.Parallel()
	testenv.RequireExecutable(t, "/bin/sh")
	for name, flags := range map[string][]string{"ordinary": nil, "resumable": {"--resumable"}} {
		t.Run(name, func(t *testing.T) { finishThroughHangup(t, flags...) })
	}
}

func finishThroughHangup(t *testing.T, flags ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	nohup := []string{"/bin/sh", "-c", `trap '' HUP; exec "$0" "$@"`}
	started, tree := startSignalledRun(ctx, t, nohup, nil, flags...)
	started.hangUp(t)
	// The background child is ended first: a node that exits and leaves a
	// process behind is not a clean success.
	if err := syscall.Kill(started.children[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	tree.open(t)
	if err := started.command.Wait(); err != nil {
		t.Fatalf("the ignored hangup was honoured: %v", err)
	}
}
