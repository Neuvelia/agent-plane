//go:build linux || darwin

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// Every process these tests signal, directly or through the command, was started
// by the test itself or by a run the test started.

// scriptNode is a Shell graph whose one node runs the script file.
func scriptNode(script string) string {
	return `schema_version: 0
id: orphan-script
inputs: {}
nodes:
  held:
    type: shell
    config: {command: /bin/sh, args: [` + strconv.Quote(script) + `]}
    outputs: {stdout: {type: string}}
edges: []
outputs: {}
`
}

func writeScript(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
}

// announced reads the CLI's watch output until it names the pid of every role.
func announced(t *testing.T, child *crashChild, roles ...string) map[string]int {
	t.Helper()
	pids := map[string]int{}
	for len(pids) < len(roles) {
		line := child.next(t)
		for _, role := range roles {
			// A whole field: "child-pid=" is also the end of "grandchild-pid=".
			for _, field := range strings.Fields(line) {
				after, found := strings.CutPrefix(field, role+"-pid=")
				if pid, err := strconv.Atoi(after); found && err == nil {
					pids[role] = pid
				}
			}
		}
	}
	return pids
}

// endOfFile reads a FIFO that the node processes write to; the channel closes
// when the last of them is gone.
func endOfFile(t *testing.T, fifo string) <-chan struct{} {
	t.Helper()
	ended := make(chan struct{})
	go func() {
		f, err := os.Open(fifo) // blocks until the node opens it for writing
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		if _, err := io.Copy(io.Discard, f); err == nil {
			close(ended)
		}
	}()
	return ended
}

func await(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(hangGuard):
		t.Fatal(what)
	}
}

// identityOf names a running process of the test.
func identityOf(t *testing.T, pid int) proctree.Identity {
	t.Helper()
	process, err := proctree.ReadProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	return process.Identity
}

// killGroupUnless ends what a failed test left behind of a group it started. It
// signals only while member, read when the test started it, is still the same
// process in that group: the number may otherwise name a stranger.
func killGroupUnless(t *testing.T, member proctree.Identity, pgid int, ended *bool) {
	t.Cleanup(func() {
		if *ended {
			return
		}
		if process, err := proctree.ReadProcess(member.PID); err == nil && process.Identity == member && process.Group == pgid {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	})
}

func TestTerminateAfterKillNineEndsAChildAndGrandchildThatIgnoreTERM(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	dir, scripts, h := t.TempDir(), t.TempDir(), newHold(t)
	held := filepath.Join(scripts, "held")
	if err := syscall.Mkfifo(held, 0o600); err != nil {
		t.Fatal(err)
	}
	block := blockOn(h.release) + "\n" // ends with the test binary at the latest
	writeScript(t, filepath.Join(scripts, "grandchild"), "trap '' TERM\necho grandchild-pid=$$\n"+block)
	writeScript(t, filepath.Join(scripts, "child"), fmt.Sprintf("trap '' TERM\necho child-pid=$$\n/bin/sh '%s' &\n%s", filepath.Join(scripts, "grandchild"), block))
	writeScript(t, filepath.Join(scripts, "leader"), fmt.Sprintf("trap '' TERM\nexec 3<>'%s'\necho leader-pid=$$\n/bin/sh '%s' &\nwait\n", held, filepath.Join(scripts, "child")))
	ended := endOfFile(t, held)
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, scriptNode(filepath.Join(scripts, "leader"))), "--store-dir", dir, "--watch")
	pids := announced(t, runner, "leader", "child", "grandchild")
	gone := false
	killGroupUnless(t, identityOf(t, pids["leader"]), pids["leader"], &gone)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pids["leader"])
	runner.kill()
	log, err := os.ReadFile(filepath.Join(dir, id, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := cli(t, "runs", "orphans", id, "--store-dir", dir); code != exitOK || !strings.Contains(out, "confirmed") || !strings.Contains(out, "--terminate") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}

	code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--cancel-grace", "200ms", "--store-dir", dir)
	if code != exitOK || !strings.Contains(out, fmt.Sprintf(`shell node "held" pid %d: forced`, pids["leader"])) {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	await(t, ended, "a process of the node still holds the FIFO")
	gone = true
	requireSameLog(t, dir, id, log)
	segments, err := store.Store{Dir: dir}.ReadProcesses(id)
	if err != nil || segments[0].Entries[0].Resolved != store.ProcessForced {
		t.Fatalf("%+v %v", segments, err)
	}
}

func requireSameLog(t *testing.T, dir, id string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, id, "events.jsonl"))
	if err != nil || string(got) != string(want) {
		t.Fatalf("the event log changed: %v", err)
	}
}

// answering is a shell that leads its own group, ignores SIGTERM and echoes
// each line it reads. ping proves that it still runs.
func answering(t *testing.T) (pid int, ping func()) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	cmd := exec.Command("/bin/sh", "-c", `trap '' TERM; while read x; do echo "$x"; done`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, inErr := cmd.StdinPipe()
	out, outErr := cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	lines := bufio.NewReader(out)
	ping = func() {
		t.Helper()
		if _, err := io.WriteString(in, "ping\n"); err != nil {
			t.Fatal(err)
		}
		if answer, err := lines.ReadString('\n'); err != nil || answer != "ping\n" {
			t.Fatalf("the process no longer answers: %q %v", answer, err)
		}
	}
	ping()
	return cmd.Process.Pid, ping
}

func TestTerminateNeverSignalsAProcessWithAnotherStartTime(t *testing.T) {
	host, err := proctree.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	pid, ping := answering(t)
	process, err := proctree.ReadProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun,
		fmt.Sprintf(`{"type":"runner","version":1,"boot_id":%q,"pid_namespace":%d,"pid":%d,"start_time":1}`, host.BootID, host.PIDNamespace, pid),
		`{"type":"starting","entry":1,"kind":"shell","node_id":"slow"}`,
		fmt.Sprintf(`{"type":"started","entry":1,"pid":%d,"start_time":%d}`, pid, process.Start+1),
		`{"type":"closed"}`)
	log := readRunFile(t, dir, "events.jsonl")
	code, out, errOut := cli(t, "runs", "orphans", orphanRun, "--terminate", "--cancel-grace", "10ms", "--store-dir", dir)
	if code != exitOK || !strings.Contains(out, "no recorded process group was signalled") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	ping()
	if readRunFile(t, dir, "events.jsonl") != log {
		t.Fatal("the event log changed")
	}
}

// requireRealRefusal expects the refusal and an unchanged run.
func requireRealRefusal(t *testing.T, dir, id, want string) {
	t.Helper()
	before := storeBytes(t, dir)
	code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--cancel-grace", "10ms", "--store-dir", dir)
	if code != exitInternal || !strings.HasPrefix(errOut, want+":") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	if fmt.Sprint(storeBytes(t, dir)) != fmt.Sprint(before) {
		t.Fatal("the refused command changed the store")
	}
}

func TestTerminateOfARunningRunIsRefusedAsLocked(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir)
	pid := h.await(t, make(chan struct{}))
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)

	requireRealRefusal(t, dir, id, "run_locked")
	if process, err := proctree.ReadProcess(pid); err != nil || !process.Live {
		t.Fatalf("the node process was touched: %+v %v", process, err)
	}
	h.open(t)
	if err := runner.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestTerminateOfARunnerThatLostItsLogIsRefused(t *testing.T) {
	dir := t.TempDir()
	writer := recordingWriter(store.Store{Dir: dir}, []byte("schema_version: 0\n"), nil)
	t.Cleanup(func() { _ = writer.Close() })
	storeEvent(t, writer, orphanRun, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	tree, err := proctree.StartRecorded(waitingChild(t), nil, writer.Processes().Recorder(store.ProcessShell, "slow"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // no grace
		if _, err := tree.Terminate(ctx, proctree.Policy{}); err != nil {
			t.Log(err)
		}
	})
	if err := writer.Append(events.Event{}); err == nil { // it cannot be encoded
		t.Fatal("the log did not fail")
	}
	requireRealRefusal(t, dir, orphanRun, "runner_alive")
	if tree.Empty() {
		t.Fatal("the node process was touched")
	}
}
