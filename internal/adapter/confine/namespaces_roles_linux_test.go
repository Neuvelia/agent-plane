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
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The roles of the test binary for the network limit.
const (
	roleLook      = "look"      // reports what the step can reach and do
	roleNested    = "nested"    // the same from namespaces the step made itself
	roleRunner    = "runner"    // runs a step without network, inside a namespace
	roleExhausted = "exhausted" // a runner on a machine that lets it make no namespace
)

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
	seen.Refused["mount"] = unix.Mount("none", os.TempDir(), "tmpfs", 0, "") != nil
	_, err := os.Open(runner + "/ns/net")
	seen.Refused["join the runner's network"] = err != nil
	_, err = os.Readlink(runner + "/fd/0")
	seen.Refused["open the runner's files"] = err != nil
	return seen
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
