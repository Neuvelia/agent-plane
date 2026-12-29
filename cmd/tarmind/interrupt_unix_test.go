//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// prepareInterruptible readies command to be interrupted; Unix needs nothing.
func prepareInterruptible(*testing.T, *exec.Cmd) {}

// interruptProcess delivers SIGINT to the started command.
func interruptProcess(t *testing.T, command *exec.Cmd) {
	t.Helper()
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
}

// processAlive reports whether the process still exists.
func processAlive(process *os.Process) bool {
	return process.Signal(syscall.Signal(0)) == nil
}
