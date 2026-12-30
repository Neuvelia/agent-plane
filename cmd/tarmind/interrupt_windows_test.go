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
// CTRL_BREAK event can target it alone, and supplies a console on headless CI.
func prepareInterruptible(t *testing.T, command *exec.Cmd) {
	t.Helper()
	if !hasConsole() {
		if os.Getenv("CI") == "" {
			t.Skip("no console attached: GenerateConsoleCtrlEvent needs one")
		}
		// CI may run as a service. The CLI inherits this console, while
		// CREATE_NEW_PROCESS_GROUP keeps the interrupt targeted at the CLI.
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		if ok, _, err := kernel.NewProc("AllocConsole").Call(); ok == 0 {
			t.Fatalf("allocate console for Ctrl+Break: %v", err)
		}
		t.Cleanup(func() {
			if ok, _, err := kernel.NewProc("FreeConsole").Call(); ok == 0 {
				t.Errorf("release test console: %v", err)
			}
		})
	}
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// hasConsole reports whether this process is attached to a console, with or
// without a window; GenerateConsoleCtrlEvent needs one.
func hasConsole() bool {
	_, err := windows.GetConsoleCP()
	return err == nil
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

// stillActive is the exit code GetExitCodeProcess reports for a running process.
const stillActive = 259 // STILL_ACTIVE

// processAlive reports whether the process is still running: os.Process.Signal
// cannot probe liveness on Windows, so ask for the exit code.
func processAlive(process *os.Process) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(process.Pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var code uint32
	return windows.GetExitCodeProcess(handle, &code) == nil && code == stillActive
}
