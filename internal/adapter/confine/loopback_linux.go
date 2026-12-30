package confine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A new network namespace holds one interface, its own loopback, which is down.
// Bringing it up gives the command a localhost that only it and what it starts
// can reach (F3.9f requirement 2). That takes the capability to configure the
// network, in the new namespace alone, which the helper is handed at the start
// and gives up with every other one before it becomes the command. Some systems
// withhold it; the command then starts without a localhost and the launch says
// so.

// loopbackName is what the kernel calls the loopback of every namespace.
const loopbackName = "lo"

// errNoLocalhost is the answer of a probe whose helper had no capability to
// bring the loopback up.
var errNoLocalhost = errors.New("the loopback of a new network namespace cannot be brought up")

// LocalhostAvailable reports whether this machine lets the runner give a command
// without a network a localhost of its own. It does what a launch does, up to
// the command, and ends. An error means no localhost, not that the network
// limit cannot be applied; NetworkAvailable answers that. The binary's main must
// call RunHelper.
func LocalhostAvailable(ctx context.Context) (err error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	request, err := json.Marshal(launch{Offline: true, Localhost: true, Probe: true})
	if err != nil {
		return err
	}
	start := &Start{request: request}
	defer func() { err = errors.Join(err, start.Close()) }()
	if err := start.openPipes(); err != nil {
		return err
	}
	command := exec.CommandContext(ctx, selfExecutable)
	command.Args, command.Env = []string{helperName, helperProtocol}, []string{}
	command.ExtraFiles, command.SysProcAttr = start.child, withLoopbackPower(inOwnNamespaces(nil))
	command.WaitDelay = time.Second
	if err := runProbe(command, start); err != nil {
		return fmt.Errorf("%w: %w", errNoLocalhost, err)
	}
	if !start.Localhost() {
		return errNoLocalhost
	}
	return nil
}

// withLoopbackPower keeps the capability to configure the new network namespace
// over the start of the helper. A system that withholds it fails that start, so
// only a launch that the probe allowed asks for it.
func withLoopbackPower(attributes *syscall.SysProcAttr) *syscall.SysProcAttr {
	attributes.AmbientCaps = append(attributes.AmbientCaps, unix.CAP_NET_ADMIN)
	return attributes
}

// Localhost reports, after Await, that the command got a localhost of its own.
func (s *Start) Localhost() bool { return s.localhost }

// raiseLoopback brings the loopback of this process's network namespace up. It
// is only called where every interface is down, in a new namespace.
func raiseLoopback() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open a socket: %w", err)
	}
	defer func() { _ = unix.Close(socket) }()
	request, err := unix.NewIfreq(loopbackName)
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(socket, unix.SIOCGIFFLAGS, request); err != nil {
		return fmt.Errorf("read the loopback's state: %w", err)
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request); err != nil {
		return fmt.Errorf("bring the loopback up: %w", err)
	}
	return nil
}

// checkOnlyLoopback accepts a loopback that is up and nothing else, and reports
// whether there is one.
func checkOnlyLoopback() (up bool, err error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false, fmt.Errorf("list the network interfaces: %w", err)
	}
	return onlyLoopback(interfaces)
}

func onlyLoopback(interfaces []net.Interface) (up bool, err error) {
	for _, device := range interfaces {
		if device.Flags&net.FlagUp == 0 {
			continue
		}
		if device.Flags&net.FlagLoopback == 0 {
			return false, errors.New("a network interface is up")
		}
		up = true
	}
	return up, nil
}
