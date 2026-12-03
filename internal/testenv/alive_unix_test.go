//go:build unix

package testenv

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestProcessAliveSeesARunningProcess(t *testing.T) {
	if !ProcessAlive(os.Getpid()) {
		t.Fatal("the test process itself must be alive")
	}
}

func TestProcessAliveTreatsAnExitedUnreapedChildAsGone(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	// Until Wait runs the child is a zombie once it has exited: kill(pid, 0)
	// still succeeds, ProcessAlive must not. The exit is asynchronous, so poll
	// with a bound; no assumption is made about how fast the child ends.
	deadline := time.Now().Add(10 * time.Second)
	for ProcessAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("an exited, unreaped child was still reported alive")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if ProcessAlive(pid) {
		t.Fatal("a reaped child was reported alive")
	}
}

// scriptedSignal returns the given kill(pid, 0) results in order, one per call.
func scriptedSignal(t *testing.T, results ...error) func(int) error {
	t.Helper()
	return func(int) error {
		if len(results) == 0 {
			t.Fatal("kill(pid, 0) probed more often than expected")
		}
		result := results[0]
		results = results[1:]
		return result
	}
}

func fixedState(zombie, known bool) func(int) (bool, bool) {
	return func(int) (bool, bool) { return zombie, known }
}

// Regression for #274: a zombie reaped between kill(pid, 0) and the state
// lookup leaves no state to read; the vanished process must not be reported
// alive.
func TestProcessAliveTreatsAProcessReapedDuringTheLookupAsGone(t *testing.T) {
	probe := livenessProbe{
		signal: scriptedSignal(t, nil, syscall.ESRCH),
		state:  fixedState(false, false),
	}
	if probe.alive(42) {
		t.Fatal("a process that vanished during the state lookup was reported alive")
	}
}

func TestProcessAliveDecidesFromTheObservedState(t *testing.T) {
	tests := []struct {
		name    string
		signals []error
		zombie  bool
		known   bool
		want    bool
	}{
		{name: "no such process", signals: []error{syscall.ESRCH}, want: false},
		{name: "running", signals: []error{nil}, known: true, want: true},
		{name: "zombie", signals: []error{nil}, zombie: true, known: true, want: false},
		{name: "state unknown, still signallable", signals: []error{nil, nil}, want: true},
		{name: "state unknown, signal not permitted", signals: []error{nil, syscall.EPERM}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe := livenessProbe{
				signal: scriptedSignal(t, tt.signals...),
				state:  fixedState(tt.zombie, tt.known),
			}
			if got := probe.alive(42); got != tt.want {
				t.Fatalf("alive = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProcessStateIsUnknownForAReapedProcess(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, known := processState(cmd.Process.Pid); known {
		t.Fatal("a reaped process must have no known state")
	}
}
