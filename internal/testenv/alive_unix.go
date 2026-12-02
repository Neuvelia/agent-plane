//go:build unix

package testenv

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// ProcessAlive reports whether pid can still run. kill(pid, 0) succeeds for a
// zombie, a process that has exited but whose parent (or an init that does not
// reap orphans, as in many containers) has not collected it yet; a zombie cannot
// run, so it is not alive here. Tests that assert "the grandchild is gone" must
// use this instead of kill(pid, 0) or they fail wherever reaping is slow.
func ProcessAlive(pid int) bool {
	return livenessProbe{signal: signalZero, state: processState}.alive(pid)
}

// livenessProbe decides liveness from two observations, a kill(pid, 0) probe
// and a process-state lookup. Both are injectable so the race between them can
// be tested deterministically (#274).
type livenessProbe struct {
	signal func(pid int) error
	state  func(pid int) (zombie, known bool)
}

// alive reports "alive" only after positively observing a non-zombie state.
// A zombie can be reaped between the first kill(pid, 0) and the state lookup,
// leaving no /proc entry and no ps output. Such a lookup proves nothing, so a
// second kill(pid, 0) decides: ESRCH means the process is gone (#274).
func (p livenessProbe) alive(pid int) bool {
	if errors.Is(p.signal(pid), syscall.ESRCH) {
		return false
	}
	zombie, known := p.state(pid)
	if !known {
		return !errors.Is(p.signal(pid), syscall.ESRCH)
	}
	return !zombie
}

func signalZero(pid int) error {
	return syscall.Kill(pid, 0)
}

// processState reads the state from /proc where it exists and from ps
// elsewhere (macOS). known is false when neither source reports a state, for
// example because the process has just been reaped.
func processState(pid int) (zombie, known bool) {
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		return stateIsZombie(procStatState(string(data)))
	}
	out, err := exec.Command("/bin/ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false, false
	}
	return stateIsZombie(strings.TrimSpace(string(out)))
}

// procStatState returns the state field of a /proc/<pid>/stat line. The
// command name is parenthesized and may contain spaces, so the state is the
// first field after the last ')'.
func procStatState(stat string) string {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(stat[i+1:])
}

func stateIsZombie(state string) (zombie, known bool) {
	if state == "" {
		return false, false
	}
	return strings.HasPrefix(state, "Z"), true
}
