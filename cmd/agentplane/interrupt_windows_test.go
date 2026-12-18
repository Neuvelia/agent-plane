//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// prepareInterruptible puts command in its own process group, so a
// CTRL_BREAK event can target it alone, and skips when the test process has
// no console to send the event from.
func prepareInterruptible(t *testing.T, command *exec.Cmd) {
	t.Helper()
	if !hasConsole() {
		t.Skip("no console attached: GenerateConsoleCtrlEvent needs one")
	}
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// hasConsole reports whether this process is attached to a console.
func hasConsole() bool {
	window, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
	if window != 0 {
		return true
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(windows.Stdout), &mode) == nil
}

// interruptProcess sends CTRL_BREAK to the command's own process group (its
// pid, as it was started with CREATE_NEW_PROCESS_GROUP), which Go delivers as
// os.Interrupt. It never targets group 0, which would hit the test runner.
func interruptProcess(t *testing.T, command *exec.Cmd) {
	t.Helper()
	pid := uint32(command.Process.Pid)
	if pid == 0 {
		t.Fatal("refusing to send CTRL_BREAK to process group 0")
	}
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, pid); err != nil {
		t.Fatal(err)
	}
}

// processAlive reports whether the process is still running: os.Process.Signal
// cannot probe liveness on Windows, so ask for the exit code.
func processAlive(process *os.Process) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(process.Pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var code uint32
	return windows.GetExitCodeProcess(handle, &code) == nil && code == 259 // STILL_ACTIVE
}
