package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// becomeSubreaper makes the orphans of a killed runner children of the test, so
// that it decides when the leader is reaped, whatever the host's init does.
func becomeSubreaper(t *testing.T) {
	t.Helper()
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Skipf("cannot become a child subreaper: %v", err)
	}
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0) })
}

func reap(t *testing.T, pid int) {
	t.Helper()
	for {
		_, err := syscall.Wait4(pid, nil, 0, nil)
		if err != syscall.EINTR {
			if err != nil {
				t.Fatalf("reaping %d: %v", pid, err)
			}
			return
		}
	}
}

func TestTerminateOnlyReportsAGroupWhoseLeaderIsGone(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	becomeSubreaper(t)
	dir, scripts, leaderHold, childHold := t.TempDir(), t.TempDir(), newHold(t), newHold(t)
	script := filepath.Join(scripts, "leader")
	writeScript(t, filepath.Join(scripts, "child"), fmt.Sprintf("echo child-pid=$$\n%s\n", blockOn(childHold.release)))
	writeScript(t, script, fmt.Sprintf("echo leader-pid=$$\n/bin/sh '%s' &\n%s\n", filepath.Join(scripts, "child"), blockOn(leaderHold.release)))
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, scriptNode(script)), "--store-dir", dir, "--watch")
	pids := announced(t, runner, "leader", "child")
	// The child is reaped last: registered first, so it runs after the kill.
	t.Cleanup(func() { _, _ = syscall.Wait4(pids["child"], nil, 0, nil) })
	gone := false
	killGroupUnless(t, identityOf(t, pids["child"]), pids["leader"], &gone)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pids["leader"])
	runner.kill()
	leaderHold.open(t)
	reap(t, pids["leader"])
	log, err := os.ReadFile(filepath.Join(dir, id, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	before := storeBytes(t, dir)

	code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--cancel-grace", "10ms", "--store-dir", dir)
	if code != exitOK || !strings.Contains(out, "left alone") || !strings.Contains(out, "leader_gone") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	if child, err := proctree.ReadProcess(pids["child"]); err != nil || !child.Live {
		t.Fatalf("the child was signalled: %+v %v", child, err)
	}
	requireSameLog(t, dir, id, log)
	if fmt.Sprint(before) != fmt.Sprint(storeBytes(t, dir)) {
		t.Fatal("the command changed the store")
	}
}
