package confine

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// inOwnNamespaces makes the process start in a new user namespace and a new
// network namespace that it owns. A Go process cannot move itself into a new
// user namespace, because it has several threads, so the runner asks for them
// at the start. The user and group IDs are mapped to themselves: files are
// created with the user's own owner, and no other ID exists inside.
func inOwnNamespaces(attributes *syscall.SysProcAttr) *syscall.SysProcAttr {
	if attributes == nil {
		attributes = &syscall.SysProcAttr{}
	}
	user, group := os.Geteuid(), os.Getegid()
	attributes.Cloneflags |= unix.CLONE_NEWUSER | unix.CLONE_NEWNET
	attributes.UidMappings = []syscall.SysProcIDMap{{ContainerID: user, HostID: user, Size: 1}}
	attributes.GidMappings = []syscall.SysProcIDMap{{ContainerID: group, HostID: group, Size: 1}}
	// An ordinary user can map its group only with setgroups denied.
	attributes.GidMappingsEnableSetgroups = false
	return attributes
}

// goOffline proves that this process has no network and takes from it what it
// could be rebuilt with: an open socket on a standard stream and the
// capabilities the new user namespace gave.
func goOffline() error {
	if err := proveOffline(); err != nil {
		return err
	}
	return dropCapabilities()
}

// goOfflineWithLocalhost is goOffline for a command that gets a loopback of its
// own: it is brought up while the capability is still there. up reports that it
// is up; where the system refuses that, the command starts without it.
func goOfflineWithLocalhost() (up bool, err error) {
	if err := proveOffline(); err != nil {
		return false, err
	}
	_ = raiseLoopback() // what came of it is read back below
	if err := dropCapabilities(); err != nil {
		return false, err
	}
	return checkOnlyLoopback()
}

func proveOffline() error {
	if err := checkNoSockets(); err != nil {
		return err
	}
	return checkNoInterface()
}

// checkNoSockets refuses a socket as a standard stream: it keeps reaching what
// it was connected to. The other descriptors are closed before the command
// starts. The runner itself passes pipes and /dev/null.
func checkNoSockets() error {
	for fd := range launchFD {
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			return fmt.Errorf("check standard stream %d: %w", fd, err)
		}
		if stat.Mode&unix.S_IFMT == unix.S_IFSOCK {
			return fmt.Errorf("standard stream %d is a socket", fd)
		}
	}
	return nil
}

// checkNoInterface accepts interfaces that are down only. A new network
// namespace holds a loopback that is not configured, and on some machines
// tunnel devices that are down as well.
func checkNoInterface() error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return fmt.Errorf("list the network interfaces: %w", err)
	}
	for _, device := range interfaces {
		if device.Flags&net.FlagUp != 0 {
			return errors.New("a network interface is up")
		}
	}
	return nil
}

// dropCapabilities empties the capability sets of the calling thread and proves
// it. A process that is not root in its namespace has lost them already when
// it was executed; root keeps them until here.
func dropCapabilities() error {
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("clear the ambient capabilities: %w", err)
	}
	sets, err := heldCapabilities()
	if err != nil {
		return err
	}
	if sets[0].Effective&(1<<unix.CAP_SETPCAP) != 0 {
		if err := emptyBoundingSet(); err != nil {
			return err
		}
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var none [2]unix.CapUserData
	if err := unix.Capset(&header, &none[0]); err != nil {
		return fmt.Errorf("drop the capabilities: %w", err)
	}
	if sets, err = heldCapabilities(); err != nil {
		return err
	}
	if sets != none {
		return errors.New("the process still holds capabilities")
	}
	return nil
}

func heldCapabilities() ([2]unix.CapUserData, error) {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var sets [2]unix.CapUserData
	if err := unix.Capget(&header, &sets[0]); err != nil {
		return sets, fmt.Errorf("read the capabilities: %w", err)
	}
	return sets, nil
}

// emptyBoundingSet removes what root would otherwise get back at the exec.
func emptyBoundingSet() error {
	for capability := uintptr(0); ; capability++ {
		err := unix.Prctl(unix.PR_CAPBSET_DROP, capability, 0, 0, 0)
		if errors.Is(err, unix.EINVAL) {
			return nil // past the last one the kernel knows
		}
		if err != nil {
			return fmt.Errorf("limit the capabilities: %w", err)
		}
	}
}
