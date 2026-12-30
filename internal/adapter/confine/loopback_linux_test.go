package confine

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

func requireLocalhost(t *testing.T) {
	t.Helper()
	requireNetworkNamespaces(t)
	testenv.RequireProbedLoopback(t, LocalhostAvailable(context.Background()))
}

// lookLocally runs the look role without a network, with a localhost asked for.
func lookLocally(t *testing.T, limits Limits, environment []string) (view, bool) {
	t.Helper()
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + roleLook}, environment...)
	if limits.Writes != nil {
		command.Dir = limits.Writes.Root
	}
	var output, failures bytes.Buffer
	command.Stdout, command.Stderr = &output, &failures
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
	if err := command.Wait(); err != nil {
		t.Fatalf("%v: %s", err, failures.String())
	}
	return decodeView(t, output.Bytes()), start.Localhost()
}

func requireOwnLocalhost(t *testing.T, seen view) {
	t.Helper()
	if !seen.Reached["own"] {
		t.Error("a server of the command was not reached")
	}
	if !slices.Equal(seen.Up, []string{loopbackName}) {
		t.Errorf("interfaces up: %v", seen.Up)
	}
}

// The command reaches a server it started itself and no listener of the machine,
// and keeps no capability, the one that brought its loopback up included.
//
// roadmap: F3.9f-AC1
// roadmap: F3.9f-AC9
func TestLocalhostOfACommandIsItsOwn(t *testing.T) {
	requireLocalhost(t)
	environment := listeners(t)
	seen, localhost := lookLocally(t, Limits{Offline: true, Localhost: true}, environment)
	if !localhost {
		t.Error("the launch says no localhost")
	}
	requireOwnLocalhost(t, seen)
	if !seen.Reached["own6"] {
		t.Error("a server on ::1 was not reached")
	}
	requireOffline(t, seen)
	requirePowerless(t, seen)
}

// A network limit without the request stays what a Shell step has: nothing is
// up, and no capability is handed to the helper.
func TestNetworkLimitAloneGivesNoLocalhost(t *testing.T) {
	requireNetworkNamespaces(t)
	seen, localhost := lookLocally(t, Limits{Offline: true}, listeners(t))
	if localhost || seen.Reached["own"] || len(seen.Up) != 0 {
		t.Errorf("localhost %v, own server %v, up %v", localhost, seen.Reached["own"], seen.Up)
	}
	command := exec.Command("/bin/true")
	start, err := Confine(command, Limits{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = start.Close() }()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(start.request, &fields); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, []string{"args", "env", "grants", "offline", "path"}) {
		t.Errorf("the request holds %v", got)
	}
	if len(command.SysProcAttr.AmbientCaps) != 0 {
		t.Errorf("capabilities %v are handed on", command.SysProcAttr.AmbientCaps)
	}
}

// A root runner's helper holds every capability of the namespace.
func TestRootStepWithLocalhostHoldsNoCapability(t *testing.T) {
	requireLocalhost(t)
	testenv.RequireNamespacePowers(t)
	output, err := inNewNamespace(roleLocalRunner, listeners(t)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, exitText(err))
	}
	seen := decodeView(t, output)
	if seen.UID != 0 {
		t.Fatalf("uid = %d, want the root case", seen.UID)
	}
	requireOwnLocalhost(t, seen)
	requireOffline(t, seen)
	requirePowerless(t, seen)
	if strings.Trim(seen.Capabilities["CapBnd"], "0") != "" {
		t.Errorf("CapBnd = %s, want none", seen.Capabilities["CapBnd"])
	}
}

// Where the system refuses the capability at the start, or its use in the
// helper, the command still starts without a network, and the probe and the
// launch both say that there is no localhost. The refusal is made with a filter
// on one system call.
//
// roadmap: F3.9f-AC9
func TestWithheldCapabilityStartsTheCommandWithoutLocalhost(t *testing.T) {
	requireNetworkNamespaces(t)
	for name, role := range map[string]string{"refused at the start": roleNoCapability, "refused in use": roleNoUse} {
		t.Run(name, func(t *testing.T) {
			command := exec.Command(selfExecutable)
			command.Env = append([]string{roleVariable + "=" + role}, listeners(t)...)
			output, err := command.Output()
			if err != nil {
				t.Fatalf("%v: %s", err, exitText(err))
			}
			seen := decodeView(t, output)
			if seen.Reached["own"] || len(seen.Up) != 0 {
				t.Errorf("own server %v, up %v", seen.Reached["own"], seen.Up)
			}
			requireOffline(t, seen)
			requirePowerless(t, seen)
		})
	}
}

// The capability can be withheld between the probe of a launch and its start.
func TestCapabilityLostAfterTheProbeStartsTheCommandWithoutLocalhost(t *testing.T) {
	requireLocalhost(t)
	command := exec.Command(selfExecutable)
	command.Env = append([]string{roleVariable + "=" + roleUseLost}, listeners(t)...)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, exitText(err))
	}
	seen := decodeView(t, output)
	if seen.Reached["own"] || len(seen.Up) != 0 {
		t.Errorf("own server %v, up %v", seen.Reached["own"], seen.Up)
	}
	requireOffline(t, seen)
	requirePowerless(t, seen)
}

// A socket as a standard stream keeps reaching what it is connected to, so a
// command with a localhost does not start with one either.
func TestSocketAsAStandardStreamStartsNothingWithLocalhost(t *testing.T) {
	requireLocalhost(t)
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "ours"), os.NewFile(uintptr(pair[1]), "theirs")
	defer closeAll([]*os.File{ours, theirs})
	var output bytes.Buffer
	command := exec.Command("/bin/sh", "-c", "echo ran")
	command.Env, command.Stdin, command.Stdout = []string{}, theirs, &output
	start, err := Confine(command, Limits{Offline: true, Localhost: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = start.Close() }()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	confined, err := start.Await()
	if confined || err == nil || !strings.Contains(err.Error(), "standard stream 0 is a socket") {
		t.Errorf("confined %v, await %v", confined, err)
	}
	if err := command.Wait(); err == nil || output.Len() != 0 {
		t.Errorf("the command ran: %v, %q", err, output.String())
	}
}

// Only the loopback may be up.
func TestInterfaceBesideTheLoopbackIsRefused(t *testing.T) {
	loopback := net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}
	other := net.Interface{Name: "eth0", Flags: net.FlagUp}
	down := net.Interface{Name: "tunl0"}
	for name, c := range map[string]struct {
		interfaces  []net.Interface
		up, refused bool
	}{
		"nothing is up":         {[]net.Interface{{Name: "lo", Flags: net.FlagLoopback}, down}, false, false},
		"the loopback":          {[]net.Interface{down, loopback}, true, false},
		"another one":           {[]net.Interface{other}, false, true},
		"another beside it":     {[]net.Interface{loopback, other}, false, true},
		"another one before it": {[]net.Interface{other, loopback}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			if up, err := onlyLoopback(c.interfaces); up != c.up || (err != nil) != c.refused {
				t.Errorf("up %v, err %v", up, err)
			}
		})
	}
}

func TestLocalhostNeedsTheNetworkLimit(t *testing.T) {
	if _, err := Confine(exec.Command("/bin/true"), Limits{Writes: &WriteLimit{Root: "/tmp"}, Localhost: true}); err == nil {
		t.Error("accepted")
	}
	text := `{"path":"L2Jpbi90cnVl","args":["dHJ1ZQ=="],"env":[],"grants":1,"localhost":true}`
	if request, err := readLaunch(strings.NewReader(text)); err == nil {
		t.Errorf("the helper accepted %+v", request)
	}
}

func TestLocalhostProbeLeavesNoChild(t *testing.T) {
	requireLocalhost(t)
	noChildLeft(t)
	if err := LocalhostAvailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	noChildLeft(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := LocalhostAvailable(ctx); err == nil {
		t.Error("a cancelled probe said yes")
	}
	noChildLeft(t)
}

// The whole profile of a check, with its localhost.
//
// roadmap: F3.9f-AC9
func TestCheckProfileWithLocalhost(t *testing.T) {
	requireLandlock(t)
	requireLocalhost(t)
	home, root := dirs(t)
	limits := checkLimits(home, root)
	limits.Offline, limits.Localhost = true, true
	environment := listeners(t)
	seen, localhost := lookLocally(t, limits, environment)
	if !localhost {
		t.Error("the launch says no localhost")
	}
	requireOwnLocalhost(t, seen)
	requireOffline(t, seen)
	requirePowerless(t, seen)
}
