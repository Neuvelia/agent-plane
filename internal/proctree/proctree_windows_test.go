//go:build windows

package proctree

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	stillActive         = 259
	processQueryLimited = 0x1000
	detachedProcess     = 0x00000008 // DETACHED_PROCESS: no console
)

func alive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer closeHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// inJobEnv makes a test binary place itself in a Job Object before any test
// runs, so the tests run as the "nested job" case (W7): a CI runner or a
// terminal already owns the process in a job we did not create.
const inJobEnv = "TARMIND_PROCTREE_IN_JOB"

func init() {
	if os.Getenv(inJobEnv) == "1" {
		job, err := call(pCreateJobObject, 0, 0)
		if err != nil {
			panic(err)
		}
		// The handle is kept for the life of the process; closing it would not
		// remove the process from the job anyway.
		self, _ := syscall.GetCurrentProcess()
		if _, err := call(pAssignProcessToJobObject, job, uintptr(self)); err != nil {
			panic(err)
		}
	}
	extraModes["exit-on-break"] = exitOnBreakMode
	extraModes["hold-deaf"] = holdDeafMode
	extraModes["spawn-first"] = spawnFirstMode
	extraModes["orphan"] = orphanMode
	extraModes["runner"] = runnerMode
}

// holdDeafMode handles every console control event and carries on, so only the
// job can end it. (signal.Ignore does not stop CTRL_BREAK from ending a Go
// process.)
func holdDeafMode([]string) {
	handler := syscall.NewCallback(func(uint32) uintptr { return 1 })
	if r, _, err := kernel32.NewProc("SetConsoleCtrlHandler").Call(handler, 1); r == 0 {
		fmt.Printf("handler: %v\n", err)
		os.Exit(95)
	}
	fmt.Printf("ready %d\n", os.Getpid())
	block()
}

// spawnFirstMode: the very first action is starting a descendant, which is the
// startup race an owner must win (W2). The descendant ignores CTRL_BREAK, so a
// descendant outside the job cannot be ended by the graceful request either.
// Prints "pids <leader> <descendant>" once the descendant is ready.
func spawnFirstMode([]string) {
	child := helperCmd("hold-deaf")
	out, err := child.StdoutPipe()
	if err != nil {
		os.Exit(91)
	}
	if err := child.Start(); err != nil {
		os.Exit(92)
	}
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		os.Exit(93)
	}
	fmt.Printf("pids %d %d\n", os.Getpid(), child.Process.Pid)
	block()
}

// orphanMode starts a descendant, reports both pids, then exits and leaves the
// descendant running.
func orphanMode([]string) {
	child := helperCmd("hold")
	if err := child.Start(); err != nil {
		os.Exit(92)
	}
	fmt.Printf("pids %d %d\n", os.Getpid(), child.Process.Pid)
	os.Exit(0)
}

// runnerMode is a stand-in for the runner process. It owns a "spawn-first" tree
// through proctree, reports the pids, then either blocks (so the test can kill
// the runner) or, given an argument, terminates the tree itself and reports how
// it ended.
func runnerMode(args []string) {
	cmd := helperCmd("spawn-first")
	out, err := cmd.StdoutPipe()
	if err != nil {
		os.Exit(91)
	}
	tree, err := Start(cmd)
	if err != nil {
		os.Exit(92)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		os.Exit(93)
	}
	fmt.Print(line)
	if len(args) == 0 {
		block()
	}
	outcome, err := tree.Terminate(context.Background(), Policy{Grace: runnerGrace})
	fmt.Printf("terminated %s %d %d %v\n", outcome.Method, outcome.Elapsed.Milliseconds(), outcome.Leaked, err)
	os.Exit(0)
}

const runnerGrace = 5 * time.Second

// processHandle opens a handle that outlives the process, so a recycled pid can
// never be mistaken for the original (the check is by handle, not by name).
func processHandle(t *testing.T, pid int) syscall.Handle {
	t.Helper()
	h, err := syscall.OpenProcess(synchronize|processQueryLimited|processTerminate, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	t.Cleanup(func() {
		// A failing run must not leave a survivor (a deaf descendant) behind.
		if ev, _ := syscall.WaitForSingleObject(h, 0); ev == syscall.WAIT_TIMEOUT {
			_ = syscall.TerminateProcess(h, 1)
		}
		closeHandle(h)
	})
	return h
}

func requireExited(t *testing.T, what string, h syscall.Handle, within time.Duration) {
	t.Helper()
	ev, err := syscall.WaitForSingleObject(h, uint32(within.Milliseconds()))
	if err != nil || ev != syscall.WAIT_OBJECT_0 {
		t.Errorf("%s is still running after %v (wait=%d, err=%v)", what, within, ev, err)
	}
}

// roadmap: F3.4a-AC1
func TestWindowsTerminateKillsTree(t *testing.T) {
	tree, r := startHelper(t, "spawn")
	leader, grandchild := readPIDs(t, r)
	leaderH, grandH := processHandle(t, leader), processHandle(t, grandchild)
	out, err := tree.Terminate(context.Background(), Policy{Grace: 2 * time.Second})
	t.Logf("outcome: %+v", out)
	if err != nil || out.Method == MethodAlreadyExited || out.Leaked != 0 {
		t.Fatalf("Terminate = %+v, %v", out, err)
	}
	requireExited(t, "leader", leaderH, verifyBound)
	requireExited(t, "grandchild", grandH, verifyBound)
}

// roadmap: F3.4a-AC2
func TestWindowsStartRaceKillsDescendants(t *testing.T) {
	iterations := 200
	if testing.Short() {
		iterations = 20
	}
	// The child gets a head start the owner must not let it use: without the
	// suspended start the descendant is spawned before the job owns the leader,
	// escapes it, and survives (the descendant ignores CTRL_BREAK).
	beforeAdopt = func() { time.Sleep(50 * time.Millisecond) }
	t.Cleanup(func() { beforeAdopt = nil })
	for i := 0; i < iterations; i++ {
		killFirstActionTree(t, i)
	}
}

// killFirstActionTree starts a leader whose first action spawns a descendant and
// terminates it as soon as the pids are known. A descendant that started before
// the leader was in the job would survive.
func killFirstActionTree(t *testing.T, i int) {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	cmd := helperCmd("spawn-first")
	cmd.Stdout = pw
	tree, err := Start(cmd)
	pw.Close()
	if err != nil {
		t.Fatalf("iteration %d: Start: %v", i, err)
	}
	defer tree.Wait()
	leader, grandchild := readPIDs(t, bufio.NewReader(pr))
	leaderH, grandH := processHandle(t, leader), processHandle(t, grandchild)
	out, err := tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
	if err != nil || out.Leaked != 0 {
		t.Fatalf("iteration %d: Terminate = %+v, %v", i, out, err)
	}
	requireExited(t, fmt.Sprintf("iteration %d leader", i), leaderH, verifyBound)
	requireExited(t, fmt.Sprintf("iteration %d grandchild", i), grandH, verifyBound)
}

// roadmap: F3.4a-AC3
func TestWindowsTerminateAfterExitIsIdempotent(t *testing.T) {
	tree, _ := startHelper(t, "exit")
	if err := tree.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	for i := 0; i < 2; i++ {
		out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
		if err != nil || out.Method != MethodAlreadyExited {
			t.Fatalf("Terminate #%d after exit = %+v, %v; want already_exited", i, out, err)
		}
	}
}

// A descendant that outlives its leader stays owned: the job is not released
// while it is alive, so a later Terminate still ends it.
func TestWindowsTerminateKillsDescendantOfExitedLeader(t *testing.T) {
	tree, r := startHelper(t, "orphan")
	leader, grandchild := readPIDs(t, r)
	leaderH, grandH := processHandle(t, leader), processHandle(t, grandchild)
	if err := tree.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	requireExited(t, "leader", leaderH, 5*time.Second)
	out, err := tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
	if err != nil || out.Method != MethodForced || out.Leaked != 0 {
		t.Fatalf("Terminate = %+v, %v; want forced, no leak", out, err)
	}
	requireExited(t, "descendant", grandH, verifyBound)
}

// W4: the runner dies without calling Terminate; closing the job handle with
// the process kills the whole tree.
//
// roadmap: F3.4a-AC4
func TestWindowsRunnerCrashKillsTree(t *testing.T) {
	runner := helperCmd("runner")
	out, err := runner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.Process.Kill(); runner.Wait() })
	leader, grandchild := readPIDs(t, bufio.NewReader(out))
	leaderH, grandH := processHandle(t, leader), processHandle(t, grandchild)
	if err := runner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	requireExited(t, "leader", leaderH, 5*time.Second)
	requireExited(t, "grandchild", grandH, 5*time.Second)
}

// W5: a runner with no console cannot send CTRL_BREAK; it still forces the tree
// within the grace plus the verify bound.
//
// roadmap: F3.4a-AC5
func TestWindowsDetachedRunnerForcesWithinGrace(t *testing.T) {
	runner := helperCmd("runner", "terminate")
	runner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess}
	out, err := runner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.Process.Kill(); runner.Wait() })
	r := bufio.NewReader(out)
	leader, grandchild := readPIDs(t, r)
	leaderH, grandH := processHandle(t, leader), processHandle(t, grandchild)
	var method string
	var elapsedMS, leaked int
	var errText string
	if _, err := fmt.Sscanf(readLine(t, r), "terminated %s %d %d %s", &method, &elapsedMS, &leaked, &errText); err != nil {
		t.Fatalf("parsing runner result: %v", err)
	}
	if method != string(MethodForced) || leaked != 0 || errText != "<nil>" {
		t.Fatalf("runner result: method=%s leaked=%d err=%s; want forced, 0, <nil>", method, leaked, errText)
	}
	// Tighter than the spec's grace plus verify bound: it proves the 500 ms
	// fallback (Q3), not a full grace wait, when no CTRL_BREAK can be sent.
	if bound := unavailableGraceful + verifyBound; time.Duration(elapsedMS)*time.Millisecond > bound {
		t.Fatalf("forced after %d ms, want within %v", elapsedMS, bound)
	}
	requireExited(t, "leader", leaderH, verifyBound)
	requireExited(t, "grandchild", grandH, verifyBound)
}

// isProcessInJob reports whether the current process belongs to any job.
func isCurrentProcessInJob() (bool, error) {
	proc := kernel32.NewProc("IsProcessInJob")
	self, _ := syscall.GetCurrentProcess()
	var in int32
	r, _, err := proc.Call(uintptr(self), 0, uintptr(unsafe.Pointer(&in)))
	if r == 0 {
		return false, err
	}
	return in != 0, nil
}

// Reports its own job membership so the W7 parent can tell a real nested run
// from a vacuous one.
func TestWindowsInsideJob(t *testing.T) {
	if os.Getenv(inJobEnv) != "1" {
		t.Skip("only meaningful inside the nested-job run (TestWindowsNestedJob)")
	}
	in, err := isCurrentProcessInJob()
	if err != nil || !in {
		t.Fatalf("IsProcessInJob = %v, %v; want true", in, err)
	}
}

// W7: W1-W3 hold when the test process is already in a Job Object that this
// package did not create. A second test binary places itself in a job first.
//
// roadmap: F3.4a-AC7
func TestWindowsNestedJob(t *testing.T) {
	if os.Getenv(inJobEnv) == "1" {
		t.Skip("already the nested run")
	}
	// -test.short: nesting is what W7 needs, not 200 iterations.
	args := []string{"-test.v", "-test.count=1", "-test.short",
		"-test.run=^TestWindows(InsideJob|TerminateKillsTree|StartRaceKillsDescendants|TerminateAfterExitIsIdempotent|TerminateKillsDescendantOfExitedLeader)$"}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), inJobEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("nested run failed: %v\n%s", err, out)
	}
	for _, name := range []string{"TestWindowsInsideJob", "TestWindowsTerminateKillsTree", "TestWindowsStartRaceKillsDescendants", "TestWindowsTerminateAfterExitIsIdempotent"} {
		if !strings.Contains(string(out), "--- PASS: "+name) {
			t.Errorf("nested run did not pass %s:\n%s", name, out)
		}
	}
}

// The kernel32 structs are laid out for 64-bit Windows only; a wrong size would
// make SetInformationJobObject fail every Start.
func TestWindowsStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("windows/386 is unsupported")
	}
	if got := unsafe.Sizeof(extendedLimit{}); got != 144 {
		t.Errorf("extendedLimit = %d bytes, want 144", got)
	}
	if got := unsafe.Sizeof(basicAccounting{}); got != 48 {
		t.Errorf("basicAccounting = %d bytes, want 48", got)
	}
	if got := unsafe.Sizeof(threadEntry{}); got != 28 {
		t.Errorf("threadEntry = %d bytes, want 28", got)
	}
}
