package confine

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// A terminal is a way out of the restriction that no write needs: TIOCSTI, also
// on a terminal that is open for reading only, puts text into its input, and
// the user's shell runs that text once the runner ends. Without the capability
// to administer the system the kernel allows it on the controlling terminal
// alone, and TIOCLINUX pastes on a console under the same rule. So the command
// gets neither a controlling terminal nor an open one.

// controllingTerminal names the controlling terminal of whoever opens it.
const controllingTerminal = "/dev/tty"

// detachTerminal takes the controlling terminal from this process, and so from
// all it starts, and proves that it is gone. The process group and the session
// stay, because the runner ends the node by its group. The process does not
// lead its session, so nobody else in it is affected, and it cannot take the
// terminal back: only a session leader can, and only one that no session has.
func detachTerminal() error {
	terminal, err := openControllingTerminal()
	if errors.Is(err, unix.ENXIO) {
		return nil // it has none
	}
	if err != nil {
		return fmt.Errorf("find out whether there is a controlling terminal: %w", err)
	}
	err = unix.IoctlSetInt(terminal, unix.TIOCNOTTY, 0)
	_ = unix.Close(terminal)
	if err != nil {
		return fmt.Errorf("give up the controlling terminal: %w", err)
	}
	terminal, err = openControllingTerminal()
	if err == nil {
		_ = unix.Close(terminal)
	}
	if !errors.Is(err, unix.ENXIO) {
		return errors.New("the controlling terminal could not be given up")
	}
	return nil
}

func openControllingTerminal() (int, error) {
	return unix.Open(controllingTerminal, unix.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
}

// checkStandardStreams refuses a standard stream that is a device other than a
// harmless one, a terminal above all: the kernel does not restrict what is
// already open. The runner itself passes pipes and /dev/null.
func checkStandardStreams() error {
	for fd := range launchFD {
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			return fmt.Errorf("check standard stream %d: %w", fd, err)
		}
		format := stat.Mode & unix.S_IFMT
		if format == unix.S_IFBLK || format == unix.S_IFCHR && !isHarmlessDevice(&stat) {
			return fmt.Errorf("standard stream %d is a terminal or another device", fd)
		}
	}
	return nil
}
