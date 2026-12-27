//go:build linux || darwin

package proctree

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func init() {
	// spawn-exit: leave a "hold" child behind in the group and exit.
	extraModes["spawn-exit"] = func([]string) {
		child := helperCmd("hold")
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
		os.Exit(0)
	}
}

// startRecorded starts mode under recorder, positioned like startHelper.
func startRecorded(t *testing.T, recorder Recorder, mode string) (*Tree, *bufio.Reader) {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pr.Close() })
	cmd := helperCmd(mode)
	cmd.Stdout = pw
	tree, err := StartRecorded(cmd, nil, recorder)
	pw.Close()
	if err != nil {
		t.Fatalf("StartRecorded: %v", err)
	}
	t.Cleanup(func() {
		tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
		tree.Wait()
	})
	return tree, bufio.NewReader(pr)
}

// unreapedCountsAsEmpty replaces the scan for a group whose last member is pid,
// for tests about what follows the proof. The real one may give up while other
// programs keep forking, as long as nobody has reaped the zombie.
func unreapedCountsAsEmpty(tree *Tree, pid int) {
	tree.onlyZombies = func(int) bool { return !alive(pid) }
}

// waitExited blocks until our child pid has exited and leaves it unreaped. It
// fails with ECHILD if the child was reaped already.
func waitExited(pid int) error {
	const byPID = 1     // P_PID
	var info [16]uint64 // larger than siginfo_t everywhere
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, byPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if errno == 0 {
			return nil
		}
		if errno != syscall.EINTR {
			return errno
		}
	}
}

// The child exits at once. Inside Started the test waits for that exit without
// reaping: it can only succeed if nothing has reaped the child, however long the
// recorder takes, and the zombie must still show the recorded identity.
func TestRecorderSeesTheChildBeforeItIsReapedEvenAsAZombie(t *testing.T) {
	var zombie Process
	var waitErr, readErr error
	recorder := &fakeRecorder{onStarted: func(id Identity) {
		waitErr = waitExited(id.PID)
		zombie, readErr = ReadProcess(id.PID)
	}}
	tree, _ := startRecorded(t, recorder, "exit")
	id := recorder.only(t, "starting", "started")
	if waitErr != nil {
		t.Fatalf("the child was reaped before it was recorded: %v", waitErr)
	}
	if readErr != nil {
		t.Fatalf("a zombie's identity must stay readable: %v", readErr)
	}
	if want := (Process{Identity: id, Group: id.PID, Live: false}); zombie != want {
		t.Fatalf("zombie = %+v; want %+v", zombie, want)
	}
	if err := tree.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if !tree.Empty() {
		t.Fatal("the group of a reaped childless leader must be empty")
	}
	recorder.only(t, "starting", "started", "ended")
}

// The operating system refuses the start, after os/exec accepted the command.
func TestRecorderSeesARefusedExecAsEndedWithoutStarted(t *testing.T) {
	notExecutable := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(notExecutable, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &fakeRecorder{}
	_, err := StartRecorded(&exec.Cmd{Path: notExecutable}, nil, recorder)
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("start error %T must stay *fs.PathError", err)
	}
	recorder.only(t, "starting", "ended")
}

func TestAnUnreadableIdentityIsNotRecordedAsStarted(t *testing.T) {
	recorder := &fakeRecorder{}
	var record recording
	record.starting(recorder)
	record.started(0) // no process has this id, so reading it fails
	recorder.only(t, "starting")
}

func TestRecorderIsToldOnceThatTheGroupIsEmpty(t *testing.T) {
	recorder := &fakeRecorder{}
	tree, r := startRecorded(t, recorder, "hold")
	pid := readReadyPID(t, r)
	if id := recorder.only(t, "starting", "started"); id.PID != pid {
		t.Fatalf("recorded pid %d; want %d", id.PID, pid)
	}
	for range 2 {
		if _, err := tree.Terminate(context.Background(), Policy{Grace: testGrace}); err != nil {
			t.Fatal(err)
		}
	}
	tree.Wait()
	if !tree.Empty() {
		t.Fatal("a terminated tree must be empty")
	}
	recorder.only(t, "starting", "started", "ended")
}

func TestEmptySignalsNothingAndIsFalseWhileABackgroundChildLives(t *testing.T) {
	recorder := &fakeRecorder{}
	tree, r := startRecorded(t, recorder, "spawn-exit")
	_, child := readPIDs(t, r)
	if err := tree.Wait(); err != nil {
		t.Fatal(err)
	}
	sent := recordSignals(tree, syscall.Kill)
	if tree.Empty() {
		t.Fatal("a group with a live background child was reported empty")
	}
	if len(*sent) != 0 || !alive(child) {
		t.Fatalf("Empty must only look: signals %v, child alive %v", *sent, alive(child))
	}
	recorder.only(t, "starting", "started")
	unreapedCountsAsEmpty(tree, child)
	if _, err := tree.Terminate(context.Background(), Policy{Grace: testGrace}); err != nil {
		t.Fatal(err)
	}
	recorder.only(t, "starting", "started", "ended")
}

// Once the group is proven empty its number may be reused, so nothing may be
// signalled although a group with that number is alive: here the held child,
// which stands for a stranger.
func TestTerminateAfterAProvenEmptySendsNoSignal(t *testing.T) {
	tree, r := startRecorded(t, nil, "hold")
	pid := readReadyPID(t, r)
	t.Cleanup(func() { _ = tree.cmd.Process.Kill() })
	tree.onlyZombies = func(int) bool { return true }
	sent := recordSignals(tree, syscall.Kill)
	if !tree.Empty() {
		t.Fatal("fixture: the group must count as proven empty")
	}
	out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
	if err != nil || out.Method != MethodAlreadyExited || len(*sent) != 0 || !alive(pid) {
		t.Fatalf("Terminate = %+v, %v, signals %v; want already_exited and none", out, err, *sent)
	}
}

func TestEmptyDoesNotWaitForATerminateInProgress(t *testing.T) {
	tree, r := startRecorded(t, nil, "ignore-term")
	readReadyPID(t, r)
	requested, escalate := make(chan struct{}), make(chan struct{})
	tree.kill = func(pid int, sig syscall.Signal) error {
		if sig == syscall.SIGTERM {
			defer close(requested)
		}
		return syscall.Kill(pid, sig)
	}
	done := make(chan error, 1)
	go func() {
		_, err := tree.Terminate(context.Background(), Policy{Grace: 30 * time.Second, Escalate: escalate})
		done <- err
	}()
	<-requested
	// Waiting for Terminate would mean waiting for the kill, hence true.
	empty := tree.Empty()
	close(escalate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if empty {
		t.Fatal("Empty waited for Terminate, or reported a live group empty")
	}
}

// While one caller is inside Ended, no other caller waits for it: the recorder
// may be waiting for a lock that the other caller holds. The deadline is only a
// hang guard.
func TestNobodyWaitsForAnotherCallersEnded(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	recorder := &fakeRecorder{onEnded: func() { close(entered); <-release }}
	tree, r := startRecorded(t, recorder, "hold")
	unreapedCountsAsEmpty(tree, readReadyPID(t, r))
	first := make(chan error, 1)
	go func() {
		_, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
		first <- err
	}()
	<-entered
	others := make(chan bool, 1)
	go func() {
		out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
		others <- tree.Empty() && err == nil && out.Method == MethodAlreadyExited
	}()
	select {
	case ok := <-others:
		if !ok {
			t.Error("the terminated tree was not reported as ended")
		}
	case <-time.After(testGrace):
		t.Error("Terminate or Empty waited for the recorder of another caller")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	recorder.only(t, "starting", "started", "ended")
}

// The race detector is the assertion: Empty and Terminate share their latches.
func TestEmptyMayRunBesideTerminate(t *testing.T) {
	recorder := &fakeRecorder{}
	tree, r := startRecorded(t, recorder, "hold")
	readReadyPID(t, r)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !tree.Empty() {
				runtime.Gosched()
			}
		}()
	}
	if _, err := tree.Terminate(context.Background(), Policy{Grace: testGrace}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	recorder.only(t, "starting", "started", "ended")
}

func TestALeakedGroupIsNotRecordedAsEnded(t *testing.T) {
	recorder := &fakeRecorder{}
	tree, r := startRecorded(t, recorder, "hold")
	readReadyPID(t, r)
	tree.kill = func(pid int, sig syscall.Signal) error {
		if sig != 0 {
			return nil // stands for a member that no signal removes
		}
		return syscall.Kill(pid, sig)
	}
	_, err := tree.Terminate(context.Background(), Policy{Grace: time.Millisecond})
	tree.kill = syscall.Kill
	var leak *LeakError
	if !errors.As(err, &leak) {
		t.Fatalf("Terminate = %v; want *LeakError", err)
	}
	recorder.only(t, "starting", "started")
}

// brokenRecorder writes to a closed file, as a record on a failing disk would.
type brokenRecorder struct {
	file           *os.File
	failAtStarting bool
	failures       []error
}

func (r *brokenRecorder) write() bool {
	_, err := r.file.WriteString("line\n")
	if err != nil {
		r.failures = append(r.failures, err)
	}
	return err == nil
}

func (r *brokenRecorder) Starting() RecordEntry {
	if r.failAtStarting && !r.write() {
		return nil
	}
	return r
}

func (r *brokenRecorder) Started(Identity) { r.write() }
func (*brokenRecorder) Ended()             {}

func TestAFailingRecorderChangesNothingForTheChild(t *testing.T) {
	for name, failAtStarting := range map[string]bool{"at starting": true, "at started": false} {
		t.Run(name, func(t *testing.T) {
			file, err := os.Create(filepath.Join(t.TempDir(), "record"))
			if err != nil {
				t.Fatal(err)
			}
			file.Close()
			recorder := &brokenRecorder{file: file, failAtStarting: failAtStarting}
			tree, r := startRecorded(t, recorder, "exit-on-term")
			pid := readReadyPID(t, r)
			if len(recorder.failures) != 1 {
				t.Fatalf("fixture: recorder failures = %v; want one", recorder.failures)
			}
			if process, err := ReadProcess(pid); err != nil || !process.Live {
				t.Fatalf("child = %+v, %v; want it alive", process, err)
			}
			out, err := tree.Terminate(context.Background(), Policy{Grace: testGrace})
			if err != nil || out.Method != MethodGraceful {
				t.Fatalf("Terminate = %+v, %v; want graceful, as without a recorder", out, err)
			}
			// Exit 0: nothing but our SIGTERM, which the helper handles, ended it.
			if err := tree.Wait(); err != nil {
				t.Fatalf("Wait: %v", err)
			}
		})
	}
}

func TestOneRecorderServesConcurrentStarts(t *testing.T) {
	const starts = 8
	recorder := &fakeRecorder{}
	errs := make([]error, starts)
	var wg sync.WaitGroup
	for i := range starts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tree, err := StartRecorded(exec.Command("/bin/sh", "-c", "exit 0"), nil, recorder)
			if err != nil {
				errs[i] = err
				return
			}
			errs[i] = tree.Wait()
			if !tree.Empty() {
				errs[i] = errors.New("group not empty after Wait")
			}
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if len(recorder.entries) != starts {
		t.Fatalf("recorded %d processes; want %d", len(recorder.entries), starts)
	}
	seen := map[Identity]bool{}
	for _, entry := range recorder.entries {
		if fmt.Sprint(entry.calls) != "[starting started ended]" || seen[entry.id] {
			t.Errorf("entry %+v: calls %v, or its identity was recorded twice", entry.id, entry.calls)
		}
		seen[entry.id] = true
	}
}

// trackingRecorder is a fakeRecorder that also wants to ask later.
type trackingRecorder struct {
	Recorder
	empty   func() bool
	settled []bool
}

func (r *trackingRecorder) Track(empty func() bool) (settle func()) {
	r.empty = empty
	return func() { r.settled = append(r.settled, empty()) }
}

// Settle reports what is true and leaves a remaining member alone.
func TestSettleAsksOnceAndSignalsNothing(t *testing.T) {
	recorder := &trackingRecorder{Recorder: &fakeRecorder{}}
	tree, out := startRecorded(t, recorder, "spawn-exit")
	var leader, child int
	line, err := out.ReadString('\n')
	if _, scan := fmt.Sscanf(line, "pids %d %d", &leader, &child); err != nil || scan != nil {
		t.Fatal(line, err, scan)
	}
	if err := tree.Wait(); err != nil {
		t.Fatal(err)
	}
	tree.Settle()
	if len(recorder.settled) != 1 || recorder.settled[0] {
		t.Fatalf("settled %v, want one look that finds the child", recorder.settled)
	}
	if err := syscall.Kill(child, 0); err != nil {
		t.Fatal("the child was touched", err)
	}
}

func TestSettleWithoutATrackerDoesNothing(t *testing.T) {
	var none *Tree
	none.Settle()
	tree, _ := startRecorded(t, &fakeRecorder{}, "hold")
	tree.Settle()
}
