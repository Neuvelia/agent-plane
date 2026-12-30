package confine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The roles of the test binary for the network limit.
const (
	roleLook      = "look"      // reports what the step can reach and do
	roleControl   = "control"   // the same for a step held to nothing, without the mount
	roleNested    = "nested"    // the same from namespaces the step made itself
	roleRunner    = "runner"    // runs a step without network, inside a namespace
	roleExhausted = "exhausted" // a runner on a machine that lets it make no namespace
	// Runners of a step that asks for a localhost: root of a namespace, and on
	// systems that refuse the capability, or its use.
	roleLocalRunner  = "local-runner"
	roleNoCapability = "no-capability"
	roleNoUse        = "no-use"
	roleUseLost      = "use-lost" // the capability works for the probe alone
	// roleMark writes a file: a command that must not start.
	roleMark = "mark"
)

// markVariable names the file of roleMark.
const markVariable = "TARMIND_CONFINE_TEST_MARK"

// The addresses the step is asked to reach, all opened by the test.
const (
	tcpVariable      = "TARMIND_CONFINE_TEST_TCP"
	abstractVariable = "TARMIND_CONFINE_TEST_ABSTRACT"
	socketVariable   = "TARMIND_CONFINE_TEST_SOCKET"
)

// view is what a step reports about itself.
type view struct {
	UID, GID, PID int
	Reached       map[string]bool
	Capabilities  map[string]string
	NoNewPrivs    string
	// Refused holds the privileged actions that did not work.
	Refused map[string]bool
	// Up holds the network interfaces that are up.
	Up []string
}

func look() view {
	seen := view{UID: os.Getuid(), GID: os.Getgid(), PID: os.Getpid(), Reached: map[string]bool{}, Capabilities: map[string]string{}, Refused: map[string]bool{}}
	for name, address := range map[string][2]string{
		"tcp":      {"tcp", os.Getenv(tcpVariable)},
		"abstract": {"unix", os.Getenv(abstractVariable)},
		"socket":   {"unix", os.Getenv(socketVariable)},
		// A UDP dial sends nothing; it asks for a route to a documentation address.
		"route": {"udp", "192.0.2.1:9"},
	} {
		connection, err := net.DialTimeout(address[0], address[1], 5*time.Second)
		if err == nil {
			_ = connection.Close()
		}
		seen.Reached[name] = err == nil
	}
	seen.Reached["own"] = servesItself("tcp4", "127.0.0.1:0")
	seen.Reached["own6"] = servesItself("tcp6", "[::1]:0")
	interfaces, _ := net.Interfaces()
	for _, device := range interfaces {
		if device.Flags&net.FlagUp != 0 {
			seen.Up = append(seen.Up, device.Name)
		}
	}
	status, _ := os.ReadFile("/proc/self/status")
	for line := range strings.Lines(string(status)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		if strings.HasPrefix(key, "Cap") {
			seen.Capabilities[key] = strings.TrimSpace(value)
		}
		if key == "NoNewPrivs" {
			seen.NoNewPrivs = strings.TrimSpace(value)
		}
	}
	runner := "/proc/" + strconv.Itoa(os.Getppid())
	seen.Refused["configure loopback"] = bringLoopbackUp() != nil
	_, err := os.Open(runner + "/ns/net")
	seen.Refused["join the runner's network"] = err != nil
	_, err = os.Readlink(runner + "/fd/0")
	seen.Refused["open the runner's files"] = err != nil
	return seen
}

// lookHeld also tries to mount over the temporary directory. It is for a held
// step only: as root, a step held to nothing would succeed, and the mount would
// hide that directory from the whole machine.
func lookHeld() view {
	seen := look()
	seen.Refused["mount"] = unix.Mount("none", os.TempDir(), "tmpfs", 0, "") != nil
	return seen
}

// servesItself starts a server and connects to it, as a test suite does.
func servesItself(network, address string) bool {
	listener, err := net.Listen(network, address)
	if err != nil {
		return false
	}
	defer func() { _ = listener.Close() }()
	connection, err := net.DialTimeout(network, listener.Addr().String(), 5*time.Second)
	if err != nil {
		return false
	}
	return connection.Close() == nil
}

func bringLoopbackUp() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(socket) }()
	request, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	request.SetUint16(unix.IFF_UP)
	return unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request)
}

// inNewNamespace is the test binary started as root of a user namespace of its
// own, which is also how a root runner looks to the helper.
func inNewNamespace(role string, environment []string) *exec.Cmd {
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + role}, environment...)
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  unix.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
	}
	return command
}

func playNetworkRole(role string) {
	var err error
	switch role {
	case roleLook:
		err = json.NewEncoder(os.Stdout).Encode(lookHeld())
	case roleControl:
		err = json.NewEncoder(os.Stdout).Encode(look())
	case roleNested:
		nested := inNewNamespace(roleLook, os.Environ()[1:])
		nested.SysProcAttr.Cloneflags |= unix.CLONE_NEWNET
		nested.Stdout, nested.Stderr = os.Stdout, os.Stderr
		err = nested.Run()
	case roleRunner:
		err = runOffline(os.Environ()[1:], os.Stdout)
	case roleExhausted:
		err = runExhausted()
	case roleLocalRunner:
		err = runLocal(os.Environ()[1:], true)
	case roleNoCapability:
		err = errors.Join(refuseSystemCall(unix.SYS_PRCTL, unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE), runLocal(os.Environ()[1:], false))
	case roleNoUse:
		err = errors.Join(refuseSystemCall(unix.SYS_IOCTL, -1, unix.SIOCSIFFLAGS), runLocal(os.Environ()[1:], false))
	case roleUseLost:
		err = runLosingUse(os.Environ()[1:])
	case roleMark:
		err = os.WriteFile(os.Getenv(markVariable), nil, 0o600)
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// runOffline runs the look role without a network and writes what it reports.
func runOffline(environment []string, out io.Writer) error {
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + roleLook}, environment...)
	command.Stdout, command.Stderr = out, os.Stderr
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		return err
	}
	defer func() { _ = start.Close() }()
	if err := command.Start(); err != nil {
		return err
	}
	_, answer := start.Await()
	return errors.Join(answer, command.Wait())
}

// runExhausted forbids further user namespaces in its own namespace, which
// changes nothing on the machine, and tries the probe and a launch.
func runExhausted() error {
	if err := os.WriteFile("/proc/sys/user/max_user_namespaces", []byte("0"), 0o600); err != nil {
		return fmt.Errorf("forbid namespaces: %w", err)
	}
	if NetworkAvailable(context.Background()) == nil {
		return errors.New("the probe found the namespaces available")
	}
	command := exec.Command("/bin/sh", "-c", "echo ran")
	command.Env, command.Stdout = []string{}, os.Stdout
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		return err
	}
	defer func() { _ = start.Close() }()
	if command.Start() == nil {
		return errors.New("the command started")
	}
	return nil
}

// runLocal runs the look role without a network and with a localhost asked for,
// writes what it reports, and checks that the probe and the launch say want.
func runLocal(environment []string, want bool) error {
	if got := LocalhostAvailable(context.Background()) == nil; got != want {
		return fmt.Errorf("the probe says %v", got)
	}
	return launchLocal(environment, want, func() error { return nil })
}

// runLosingUse lets the probe of the launch pass and refuses the use of the
// capability from then on.
func runLosingUse(environment []string) error {
	return launchLocal(environment, false, func() error {
		return refuseSystemCall(unix.SYS_IOCTL, -1, unix.SIOCSIFFLAGS)
	})
}

// launchLocal does what between says after the launch is prepared and before it
// starts.
func launchLocal(environment []string, want bool, between func() error) error {
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + roleLook}, environment...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	start, err := Confine(command, Limits{Offline: true, Localhost: true})
	if err != nil {
		return err
	}
	defer func() { _ = start.Close() }()
	if err := errors.Join(between(), command.Start()); err != nil {
		return err
	}
	_, answer := start.Await()
	if err := errors.Join(answer, command.Wait()); err != nil {
		return err
	}
	if start.Localhost() != want {
		return fmt.Errorf("the launch says %v", start.Localhost())
	}
	return nil
}

// refuseSystemCall makes one system call fail with "operation not permitted"
// for this process and everything it starts, as a system that withholds a
// capability does. first is -1 for any first argument.
func refuseSystemCall(number, first, second int) error {
	const (
		load  = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		leave = unix.BPF_RET | unix.BPF_K
	)
	// The offsets are those of seccomp_data: the number, then the arguments.
	filter := []unix.SockFilter{{Code: load, K: 0}, {Code: equal, K: uint32(number), Jf: 5}}
	if first >= 0 {
		filter = append(filter, unix.SockFilter{Code: load, K: 16}, unix.SockFilter{Code: equal, K: uint32(first), Jf: 3})
	} else {
		filter[1].Jf = 3
	}
	filter = append(filter,
		unix.SockFilter{Code: load, K: 24}, unix.SockFilter{Code: equal, K: uint32(second), Jf: 1},
		unix.SockFilter{Code: leave, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		unix.SockFilter{Code: leave, K: unix.SECCOMP_RET_ALLOW})
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program))); errno != 0 {
		return fmt.Errorf("install the filter: %w", errno)
	}
	return nil
}
