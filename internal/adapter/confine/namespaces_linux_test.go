package confine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/testenv"
	"golang.org/x/sys/unix"
)

func requireNetworkNamespaces(t *testing.T) {
	t.Helper()
	testenv.RequireProbedNetworkNamespaces(t, NetworkAvailable(context.Background()))
}

// listeners opens one listener of each kind and returns the environment that
// names them.
func listeners(t *testing.T) []string {
	t.Helper()
	abstract := "@tarmind-confine-test-" + strconv.Itoa(os.Getpid()) + "-" + filepath.Base(t.TempDir())
	socket := filepath.Join(t.TempDir(), "s")
	environment := []string{}
	for variable, address := range map[string][2]string{tcpVariable: {"tcp", "127.0.0.1:0"}, abstractVariable: {"unix", abstract}, socketVariable: {"unix", socket}} {
		listener, err := net.Listen(address[0], address[1])
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		named := address[1]
		if address[0] == "tcp" {
			named = listener.Addr().String()
		}
		environment = append(environment, variable+"="+named)
	}
	return environment
}

func decodeView(t *testing.T, output []byte) view {
	t.Helper()
	var seen view
	if err := json.Unmarshal(output, &seen); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	return seen
}

// lookWith runs the look role held to limits; a nil Writes and no Offline means
// not held at all, which runs the control role.
func lookWith(t *testing.T, root string, limits Limits, environment []string) (view, int) {
	t.Helper()
	held := limits.Offline || limits.Writes != nil
	role := roleControl
	if held {
		role = roleLook
	}
	command := exec.Command(selfExecutable)
	command.Dir, command.Env = root, append([]string{roleVariable + "=" + role}, environment...)
	var output, failures bytes.Buffer
	command.Stdout, command.Stderr = &output, &failures
	if held {
		start, err := Confine(command, limits)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = start.Close() }()
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := start.Await(); err != nil {
			t.Fatal(err)
		}
	} else if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("%v: %s", err, failures.String())
	}
	return decodeView(t, output.Bytes()), command.Process.Pid
}

func requireOffline(t *testing.T, seen view) {
	t.Helper()
	for _, name := range []string{"tcp", "abstract", "route"} {
		if seen.Reached[name] {
			t.Errorf("%s was reached without a network", name)
		}
	}
}

func requirePowerless(t *testing.T, seen view) {
	t.Helper()
	for _, set := range []string{"CapInh", "CapPrm", "CapEff", "CapAmb"} {
		if strings.Trim(seen.Capabilities[set], "0") != "" || seen.Capabilities[set] == "" {
			t.Errorf("%s = %q, want none", set, seen.Capabilities[set])
		}
	}
	if seen.NoNewPrivs != "1" {
		t.Errorf("NoNewPrivs = %q", seen.NoNewPrivs)
	}
	if _, tried := seen.Refused["mount"]; !tried {
		t.Error("the step did not try to mount")
	}
	for action, refused := range seen.Refused {
		if !refused {
			t.Errorf("the step could %s", action)
		}
	}
}

// The control run is held to nothing, so as root it is able to mount: a probe
// that did would stay, and hide the temporary directory from the whole machine.
func TestControlRunLeavesNoMount(t *testing.T) {
	mounts := func() string {
		t.Helper()
		info, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			t.Fatal(err)
		}
		return string(info)
	}
	environment := listeners(t)
	root := t.TempDir()
	before := mounts()
	lookWith(t, root, Limits{}, environment)
	if after := mounts(); after != before {
		t.Errorf("the control run changed the mounts:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// Neither loopback nor anything outside is reachable; a Unix socket with a file
// path is, which is the rule the limit states.
//
// roadmap: F3.9-AC15
func TestCommandWithoutNetworkReachesNoListener(t *testing.T) {
	requireNetworkNamespaces(t)
	environment := listeners(t)
	free, _ := lookWith(t, t.TempDir(), Limits{}, environment)
	// Checked here as well as by TestControlRunLeavesNoMount, which only goes
	// red as root: an ordinary user is refused the mount.
	if _, tried := free.Refused["mount"]; tried {
		t.Error("the control run tried to mount")
	}
	for _, name := range []string{"tcp", "abstract", "socket"} {
		if !free.Reached[name] {
			t.Fatalf("the control run does not reach %s: %+v", name, free)
		}
	}
	held, _ := lookWith(t, t.TempDir(), Limits{Offline: true}, environment)
	requireOffline(t, held)
	if !held.Reached["socket"] {
		t.Error("a Unix socket with a file path was not reached")
	}
}

// roadmap: F3.9-AC15
func TestCommandWithoutNetworkKeepsItsIdentityAndHasNoPower(t *testing.T) {
	requireNetworkNamespaces(t)
	seen, pid := lookWith(t, t.TempDir(), Limits{Offline: true}, listeners(t))
	if seen.UID != os.Getuid() || seen.GID != os.Getgid() {
		t.Errorf("identity %d:%d, want %d:%d", seen.UID, seen.GID, os.Getuid(), os.Getgid())
	}
	if seen.PID != pid {
		t.Errorf("the command sees itself as %d, the runner as %d", seen.PID, pid)
	}
	requirePowerless(t, seen)
}

func TestFilesOfACommandWithoutNetworkHaveTheUsersOwner(t *testing.T) {
	requireNetworkNamespaces(t)
	root := t.TempDir()
	command := exec.Command("/bin/sh", "-c", "echo x > made")
	command.Dir, command.Env = root, []string{}
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	var made unix.Stat_t
	if err := unix.Stat(filepath.Join(root, "made"), &made); err != nil {
		t.Fatal(err)
	}
	if int(made.Uid) != os.Geteuid() || int(made.Gid) != os.Getegid() {
		t.Errorf("owner %d:%d", made.Uid, made.Gid)
	}
}

// A user namespace the step makes itself leads to another empty network, never
// back to the runner's.
func TestNestedNamespacesGiveNoNetworkBack(t *testing.T) {
	requireNetworkNamespaces(t)
	testenv.RequireNamespacePowers(t)
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + roleNested}, listeners(t)...)
	var output, failures bytes.Buffer
	command.Stdout, command.Stderr = &output, &failures
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("%v: %s", err, failures.String())
	}
	requireOffline(t, decodeView(t, output.Bytes()))
}

// A root runner keeps its capabilities over the exec of the helper, so the
// helper has to drop them.
func TestRootStepWithoutNetworkHoldsNoCapability(t *testing.T) {
	requireNetworkNamespaces(t)
	testenv.RequireNamespacePowers(t)
	output, err := inNewNamespace(roleRunner, listeners(t)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, exitText(err))
	}
	seen := decodeView(t, output)
	if seen.UID != 0 {
		t.Fatalf("uid = %d, want the root case", seen.UID)
	}
	requireOffline(t, seen)
	requirePowerless(t, seen)
	if strings.Trim(seen.Capabilities["CapBnd"], "0") != "" {
		t.Errorf("CapBnd = %s, want none", seen.Capabilities["CapBnd"])
	}
}

func exitText(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(exit.Stderr)
	}
	return ""
}

// Where the namespaces cannot be made, the probe says so and a launch that
// counted on them starts nothing.
//
// roadmap: F3.9-AC8
func TestWithoutNamespacesProbeFailsAndNothingStarts(t *testing.T) {
	requireNetworkNamespaces(t)
	testenv.RequireNamespacePowers(t)
	output, err := inNewNamespace(roleExhausted, nil).Output()
	if err != nil || strings.Contains(string(output), "ran") {
		t.Fatalf("%v: %s%s", err, output, exitText(err))
	}
}

// An open connection of the runner does not come along, whoever left it open.
func TestOpenSocketOfTheRunnerDoesNotReachACommandWithoutNetwork(t *testing.T) {
	requireNetworkNamespaces(t)
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0) // without close-on-exec
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[0])
	defer unix.Close(pair[1])
	inherited, err := unix.FcntlInt(uintptr(pair[0]), unix.F_DUPFD, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(inherited)
	command := exec.Command("/bin/sh", "-c", fmt.Sprintf("test ! -e /proc/self/fd/%d", inherited))
	command.Env = []string{}
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("the socket reached the command: %v", err)
	}
}

func TestSocketAsStandardStreamIsRefused(t *testing.T) {
	requireNetworkNamespaces(t)
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[1])
	socket := os.NewFile(uintptr(pair[0]), "socket")
	defer socket.Close()
	command := exec.Command("/bin/true")
	command.Env, command.Stdin = []string{}, socket
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	confined, err := start.Await()
	_ = command.Wait()
	var network interface{ Network() bool }
	if confined || !errors.As(err, &network) || !strings.Contains(err.Error(), "socket") {
		t.Fatalf("confined %v, err %v; want a refusal of the network limit", confined, err)
	}
}

// Both limits together: the namespaces come with the start, then the write
// rules are applied inside them.
//
// roadmap: F3.9-AC15
func TestWriteAndNetworkLimitsHoldTogether(t *testing.T) {
	requireLandlock(t)
	requireNetworkNamespaces(t)
	root := resolvedPath(t, t.TempDir())
	limits := writesOnly(root, "out")
	limits.Offline = true
	seen, _ := lookWith(t, root, limits, listeners(t))
	requireOffline(t, seen)
	requirePowerless(t, seen)
	command := exec.Command("/bin/sh", "-c", `echo x > out/a && echo x > "$TMPDIR/b" && ! echo x > stray`)
	command.Dir, command.Env = root, []string{}
	start, err := Confine(command, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil || !exists(filepath.Join(root, "out", "a")) || exists(filepath.Join(root, "stray")) {
		t.Fatalf("run %v", err)
	}
}

// A command held for its network alone gets no scratch directory: its
// environment stays what it was.
func TestNetworkLimitLeavesTheEnvironmentAlone(t *testing.T) {
	requireNetworkNamespaces(t)
	command := exec.Command("/bin/sh", "-c", `printf %s "${TMPDIR-unset}"`)
	command.Env = []string{}
	var output bytes.Buffer
	command.Stdout = &output
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := start.Await(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil || output.String() != "unset" || start.base != "" {
		t.Fatalf("run %v, TMPDIR %q, scratch %q", err, output.String(), start.base)
	}
}

// noChildLeft asks the kernel: with no child at all, waiting for one fails.
func noChildLeft(t *testing.T) {
	t.Helper()
	if pid, err := unix.Wait4(-1, nil, unix.WNOHANG, nil); !errors.Is(err, unix.ECHILD) {
		t.Fatalf("a child is left: wait = %d, %v", pid, err)
	}
}

// roadmap: F3.9-AC15
func TestFinishedOfflineStartAndProbeLeaveNoChild(t *testing.T) {
	requireNetworkNamespaces(t)
	noChildLeft(t)
	if err := NetworkAvailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	noChildLeft(t)
	lookWith(t, t.TempDir(), Limits{Offline: true}, nil)
	noChildLeft(t)
}

// The helper itself refuses a network: started without its own network
// namespace, it does not become the command.
//
// roadmap: F3.9-AC15
func TestHelperRefusesAnInterfaceThatIsUp(t *testing.T) {
	requireNetworkNamespaces(t)
	marker := filepath.Join(t.TempDir(), "ran")
	command := exec.Command("/bin/sh", "-c", `: > "$0"`, marker)
	command.Env = []string{}
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = start.Close() }()
	command.SysProcAttr.Cloneflags &^= unix.CLONE_NEWNET
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	confined, answer := start.Await()
	var network interface{ Network() bool }
	if confined || !errors.As(answer, &network) || !network.Network() || !strings.Contains(answer.Error(), "interface is up") {
		t.Fatalf("confined %v, %v", confined, answer)
	}
	if command.Wait() == nil || exists(marker) {
		t.Fatal("the command ran")
	}
}

// A helper that never answers is ended at the probe's bound.
func TestProbeOfAHangingHelperEndsAtItsBound(t *testing.T) {
	requireNetworkNamespaces(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := probeNetwork(ctx, 200*time.Millisecond, "/bin/sleep", "sleep", "600")
	if err == nil || ctx.Err() != nil {
		t.Fatalf("err = %v, caller's context %v", err, ctx.Err())
	}
	noChildLeft(t)
}
