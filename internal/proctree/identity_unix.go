//go:build linux || darwin

package proctree

import (
	"errors"
	"fmt"
	"syscall"
)

// confirmNoProcess turns "pid is not listed" into ErrNoProcess only when the
// kernel agrees. A process can be hidden from the caller (hidepid), and hidden
// is not gone. Signal 0 delivers nothing.
func confirmNoProcess(pid int) error {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return fmt.Errorf("process %d: %w", pid, ErrNoProcess)
	}
	return fmt.Errorf("process %d exists but cannot be read", pid)
}

// confirmNoGroup is confirmNoProcess for a group listed without a member.
func confirmNoGroup(pgid int) error {
	if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
		return nil
	}
	return fmt.Errorf("process group %d exists but its members cannot be read", pgid)
}

// checkPID refuses the ids kill reads as "my group" or "every process".
func checkPID(pid int) error {
	if pid < 1 {
		return fmt.Errorf("invalid process id %d", pid)
	}
	return nil
}

// checkGroup also refuses 1: kill(-1) addresses every process.
func checkGroup(pgid int) error {
	if pgid < 2 {
		return fmt.Errorf("invalid process group id %d", pgid)
	}
	return nil
}
