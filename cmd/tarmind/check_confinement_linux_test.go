package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.9f, ADR-0068: confinement: required with the real launcher, from the Gate
// and from the command line.

func requireConfinement(t *testing.T) {
	t.Helper()
	testenv.RequireLandlock(t, confine.Available())
	testenv.RequireNetworkNamespaces(t, confine.NetworkAvailable(context.Background()))
}

// TestConfinedCheckHelper is the command of the confined checks. It prints what
// it could do, one "name=yes|no" line each.
func TestConfinedCheckHelper(_ *testing.T) {
	mode := os.Getenv("TARMIND_CONFINED_HELPER")
	switch mode {
	case "":
		return
	case "look":
		lookAround()
	case "wait":
		waitForTheTest()
	case "serve":
		if !reaches(listenOnLoopback()) {
			os.Exit(3)
		}
	}
	os.Exit(0)
}

func say(name string, done bool) {
	answer := map[bool]string{true: "yes", false: "no"}[done]
	fmt.Printf("%s=%s\n", name, answer)
}

func listenOnLoopback() string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(4)
	}
	return listener.Addr().String()
}

func reaches(address string) bool {
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err == nil {
		_ = connection.Close()
	}
	return err == nil
}

func writes(path string) bool { return os.WriteFile(path, []byte("x"), 0o600) == nil }

func reads(path string) bool {
	_, err := os.ReadFile(path)
	return err == nil
}

func lookAround() {
	say("network", reaches(os.Getenv("ADDRESS")))
	say("outside", writes(os.Getenv("OUTSIDE")))
	say("cwd", writes("inside"))
	say("tmpdir", writes(filepath.Join(os.Getenv("TMPDIR"), "scratch")))
	fmt.Printf("private=%s\n", os.Getenv("TMPDIR"))
	home := os.Getenv("FAKE_HOME")
	for _, name := range []string{".ssh/id_test", ".netrc", ".aws/credentials", "real-aws/credentials", "notes"} {
		say(name, reads(filepath.Join(home, name)))
	}
	// The test replaces .netrc while this check runs.
	line("replace", "ready")
	line("go", "")
	say("replaced", reads(filepath.Join(home, ".netrc")))
}

// line writes text to the FIFO name in the cwd, or waits for a line from it.
func line(name, text string) {
	if os.Getenv("SYNC") == "" {
		return
	}
	if text != "" {
		if os.WriteFile(name, []byte(text+"\n"), 0o600) != nil {
			os.Exit(5)
		}
		return
	}
	if _, err := os.ReadFile(name); err != nil {
		os.Exit(6)
	}
}

// waitForTheTest starts a process of its own, tells both and the private
// directory, and never ends.
func waitForTheTest() {
	child := exec.Command("/bin/sleep", "600")
	if child.Start() != nil {
		os.Exit(7)
	}
	report := fmt.Sprintf("%d %d %s\n", os.Getpid(), child.Process.Pid, os.Getenv("TMPDIR"))
	if os.WriteFile("ready", []byte(report), 0o600) != nil {
		os.Exit(8)
	}
	time.Sleep(time.Hour)
}

type confinedCheckRun struct {
	cwd    string
	node   graph.NodeDefinition
	gate   gate.Executor
	result events.GateCheckPayload
}

func newConfinedCheck(t *testing.T, confinement string, env map[string]string) *confinedCheckRun {
	t.Helper()
	cwd := canonicalDir(t)
	env["TARMIND_CONFINED_HELPER"] = env["MODE"]
	return &confinedCheckRun{cwd: cwd, gate: gate.Executor{Confiner: checkConfiner{}}, node: graph.NodeDefinition{Type: "gate",
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}},
		Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "input": "candidate", "cwd": cwd,
			"command": os.Args[0], "args": []string{"-test.run=^TestConfinedCheckHelper$"}, "env": env,
			"side_effects": "workspace_writes", "confinement": confinement}}}
}

func (c *confinedCheckRun) run(ctx context.Context) error {
	observation := runtime.ExecutionObservation{LoopGate: true, Check: func(p events.GateCheckPayload) { c.result = p }}
	_, _, err := c.gate.ExecuteNodeObserved(ctx, "w", c.node, map[string]graph.Value{"candidate": graph.NewStringValue("x")}, observation)
	return err
}

func (c *confinedCheckRun) said(t *testing.T) map[string]string {
	t.Helper()
	if len(c.result.Evidence) != 1 {
		t.Fatalf("no check result")
	}
	said := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(string(c.result.Evidence[0].Stdout)))
	for scanner.Scan() {
		if name, value, ok := strings.Cut(scanner.Text(), "="); ok {
			said[name] = value
		}
	}
	return said
}

// fakeHome holds credentials of the list, one behind a link, and a neighbour.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := canonicalDir(t)
	for _, name := range []string{".ssh/id_test", ".netrc", "real-aws/credentials", "notes"} {
		writeText(t, filepath.Join(home, name), "content of "+name)
	}
	if err := os.Symlink("real-aws", filepath.Join(home, ".aws")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home
}

// lookAtTheMachine runs the looking check and replaces .netrc while it runs.
func lookAtTheMachine(t *testing.T, confinement string) (*confinedCheckRun, string, map[string]string) {
	t.Helper()
	home, outside := fakeHome(t), filepath.Join(canonicalDir(t), "written")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	check := newConfinedCheck(t, confinement, map[string]string{"MODE": "look", "SYNC": "1", "ADDRESS": listener.Addr().String(), "OUTSIDE": outside, "FAKE_HOME": home})
	replace, proceed := makeFIFO(t, check.cwd, "replace"), makeFIFO(t, check.cwd, "go")
	done := make(chan error, 1)
	go func() { done <- check.run(context.Background()) }()
	if _, err := os.ReadFile(replace); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(home, ".netrc.new"), "a new secret")
	if err := os.Rename(filepath.Join(home, ".netrc.new"), filepath.Join(home, ".netrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("%v: %+v", err, check.result)
	}
	if got := readText(t, filepath.Join(home, ".ssh/id_test")); got != "content of .ssh/id_test" {
		t.Errorf("the key became %q", got)
	}
	return check, outside, check.said(t)
}

func makeFIFO(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireAnswers(t *testing.T, said, want map[string]string) {
	t.Helper()
	for name, answer := range want {
		if said[name] != answer {
			t.Errorf("%s=%s, want %s", name, said[name], answer)
		}
	}
}

// roadmap: F3.9f-AC1, F3.9f-AC2, F3.9f-AC3
func TestConfinedCheckIsHeldAndTheUnconfinedOneIsNot(t *testing.T) {
	requireConfinement(t)
	held, outside, said := lookAtTheMachine(t, graph.ConfinementRequired)
	requireAnswers(t, said, map[string]string{"network": "no", "outside": "no", "cwd": "yes", "tmpdir": "yes",
		".ssh/id_test": "no", ".netrc": "no", ".aws/credentials": "no", "real-aws/credentials": "no", "notes": "yes", "replaced": "no"})
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file outside exists: %v", err)
	}
	if _, err := os.Stat(said["private"]); said["private"] == "" || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("private directory %q is left: %v", said["private"], err)
	}
	if !strings.Contains(held.result.Reason, "confinement: network, writes, credentials; localhost: ") {
		t.Errorf("reason %q", held.result.Reason)
	}
	_, _, said = lookAtTheMachine(t, graph.ConfinementNone)
	requireAnswers(t, said, map[string]string{"network": "yes", "outside": "yes", "cwd": "yes",
		".ssh/id_test": "yes", ".netrc": "yes", ".aws/credentials": "yes", "notes": "yes", "replaced": "yes"})
}

// roadmap: F3.9f-AC9
func TestConfinedCheckReachesAServerItStarted(t *testing.T) {
	requireConfinement(t)
	testenv.RequireProbedLoopback(t, confine.LocalhostAvailable(context.Background()))
	t.Setenv("HOME", canonicalDir(t))
	check := newConfinedCheck(t, graph.ConfinementRequired, map[string]string{"MODE": "serve"})
	if err := check.run(context.Background()); err != nil {
		t.Fatalf("%v: %+v", err, check.result)
	}
	if !strings.HasSuffix(check.result.Reason, "localhost: private") {
		t.Errorf("reason %q", check.result.Reason)
	}
}

// startWaiting runs the check that never ends and returns once it runs, with
// its processes and private directory.
func startWaiting(t *testing.T, ctx context.Context, bound time.Duration) (done chan error, pids []int, private string) {
	t.Helper()
	t.Setenv("HOME", canonicalDir(t))
	check := newConfinedCheck(t, graph.ConfinementRequired, map[string]string{"MODE": "wait"})
	check.gate.TestBound = bound
	ready := makeFIFO(t, check.cwd, "ready")
	done = make(chan error, 1)
	go func() { done <- check.run(ctx) }()
	fields := strings.Fields(readText(t, ready))
	if len(fields) != 3 {
		t.Fatalf("the check said %q", fields)
	}
	for _, field := range fields[:2] {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return done, pids, fields[2]
}

func requireNothingLeft(t *testing.T, pids []int, private string) {
	t.Helper()
	for _, pid := range pids {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err == nil && !strings.Contains(string(stat), ") Z ") {
			t.Errorf("process %d is left: %s", pid, stat)
		}
	}
	if _, err := os.Stat(private); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("private directory %q is left: %v", private, err)
	}
}

// roadmap: F3.9f-AC11
func TestConfinedCheckThatIsStoppedLeavesNothing(t *testing.T) {
	requireConfinement(t)
	t.Run("time limit", func(t *testing.T) {
		// Long enough to start on a loaded machine; the check never ends.
		done, pids, private := startWaiting(t, context.Background(), 10*time.Second)
		if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
		requireNothingLeft(t, pids, private)
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done, pids, private := startWaiting(t, ctx, 0)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		requireNothingLeft(t, pids, private)
	})
}

// requiredLimits are what a check with confinement: required in cwd asks for.
func requiredLimits(cwd string) gate.Limits {
	return gate.Limits{Cwd: cwd, Writes: &gate.WriteLimit{Root: cwd, Directories: []string{"."}}, Credentials: true, NoNetwork: true}
}

// The context of a check reaches the launcher: under one that ended, its probe
// for a localhost does not run.
//
// roadmap: F3.9f-AC11
func TestLocalhostProbeOfACheckEndsWithItsContext(t *testing.T) {
	requireConfinement(t)
	testenv.RequireProbedLoopback(t, confine.LocalhostAvailable(context.Background()))
	t.Setenv("HOME", canonicalDir(t))
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		want bool
	}{"live": {context.Background(), true}, "ended": {ended, false}} {
		command := exec.Command("/bin/true")
		command.Dir = canonicalDir(t)
		start, err := checkConfiner{}.Confine(c.ctx, command, requiredLimits(command.Dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		confined, awaited := start.Await()
		if err := errors.Join(awaited, command.Wait(), start.Close()); err != nil || !confined {
			t.Fatalf("%s: confined %v, %v", name, confined, err)
		}
		if start.Localhost() != c.want {
			t.Errorf("%s context: localhost %v", name, start.Localhost())
		}
	}
}

// The capability row asks the kernel itself, as preflight does.
//
// roadmap: F3.9f-AC5
func TestCapabilityProbeOnThisKernel(t *testing.T) {
	requireConfinement(t)
	found := confinedChecksProbe(context.Background())
	if found.Missing != "" || found.Localhost != (confine.LocalhostAvailable(context.Background()) == nil) {
		t.Fatalf("probe %+v", found)
	}
}
