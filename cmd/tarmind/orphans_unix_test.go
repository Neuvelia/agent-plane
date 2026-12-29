//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// waitingChild runs until the test binary ends: the test holds the only write
// end of its standard input, so however the test ends, the child reads
// end-of-file and exits.
func waitingChild(t *testing.T) *exec.Cmd {
	t.Helper()
	in, held, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errors.Join(in.Close(), held.Close()) })
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIHelperProcess$", "--", "wait-stdin")
	cmd.Env = append(os.Environ(), "TARMIND_CLI_HELPER=1")
	cmd.Stdin = in
	return cmd
}

// A CLI run that lost its log keeps executing: it is not an orphan of anybody.
func TestRunThatLostItsLogIsALiveRunnerNotOrphans(t *testing.T) {
	dir := t.TempDir()
	writer := recordingWriter(store.Store{Dir: dir}, []byte("schema_version: 0\n"), nil)
	t.Cleanup(func() { _ = writer.Close() })
	storeEvent(t, writer, orphanRun, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	recorder := writer.Processes().Recorder(store.ProcessShell, "slow")
	tree, err := proctree.StartRecorded(waitingChild(t), nil, recorder)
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
	before := storeBytes(t, dir)

	code, out, errOut := cli(t, "runs", "orphans", orphanRun, "--store-dir", dir)
	for _, want := range []string{"still being executed without a log; its processes are not orphans", "runner alive, pid " + strconv.Itoa(os.Getpid()), `shell node "slow" pid`, ": confirmed", "the record is incomplete"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Fatalf("code=%d output lacks %q: %q %q", code, want, out, errOut)
		}
	}
	var stderr bytes.Buffer
	reportOrphansOnServeStart(context.Background(), newProcessReporter(store.Store{Dir: dir}), &stderr)
	if stderr.String() != "" {
		t.Fatalf("serve line %q for a live runner", stderr.String())
	}
	if after := storeBytes(t, dir); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("the reports changed the store")
	}
	if tree.Empty() {
		t.Fatal("the node process must still be running after the reports")
	}
}

// killBeforeStarted kills the process between the start of a child and the
// `started` line, the window the record cannot close (ADR-0083 decision 2).
type killBeforeStarted struct{ inner proctree.Recorder }

func (k killBeforeStarted) Starting() proctree.RecordEntry {
	k.inner.Starting()
	return k
}

func (killBeforeStarted) Started(identity proctree.Identity) {
	fmt.Printf("child %d\n", identity.PID)
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	select {}
}

func (killBeforeStarted) Ended() {}

func TestOrphanStartWindowHelper(t *testing.T) {
	if os.Getenv(crashHelperEnv) != "orphan-window" {
		return
	}
	writer := recordingWriter(store.Store{Dir: helperArgs()[0]}, []byte("schema_version: 0\n"), nil)
	storeEvent(t, writer, orphanRun, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	recorder := killBeforeStarted{writer.Processes().Recorder(store.ProcessShell, "slow")}
	child := waitingChild(t)
	child.Stdin = os.Stdin // held by the outer test: it must outlive this process
	_, _ = proctree.StartRecorded(child, nil, recorder)
	os.Exit(90) // not reached
}

func TestKillBetweenStartAndRecordGivesUnidentified(t *testing.T) {
	dir := t.TempDir()
	runner := startCrashChild(t, "TestOrphanStartWindowHelper", "orphan-window", false, dir)
	line := runner.next(t)
	pid, err := strconv.Atoi(strings.TrimPrefix(line, "child "))
	if err != nil || pid < 2 {
		t.Fatalf("child line %q", line)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	runner.kill()

	code, out, errOut := cli(t, "runs", "orphans", "--store-dir", dir)
	for _, want := range []string{"runner over", `shell node "slow": unidentified`, "cannot be identified"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Fatalf("code=%d output lacks %q: %q %q", code, want, out, errOut)
		}
	}
	if child, err := proctree.ReadProcess(pid); err != nil || !child.Live {
		t.Fatalf("the report must leave the unidentified child alone: %+v %v", child, err)
	}
}

func TestServeStartPrintsTheOrphanLineAfterItsAnnouncement(t *testing.T) {
	host, err := proctree.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun,
		fmt.Sprintf(`{"type":"runner","version":1,"boot_id":%q,"pid_namespace":%d,"pid":%d,"start_time":1}`, host.BootID, host.PIDNamespace, os.Getpid()),
		`{"type":"starting","entry":1,"kind":"shell","node_id":"slow"}`)
	applied := make(chan struct{}, 1)
	previous := onRetentionApplied
	onRetentionApplied = func() { applied <- struct{}{} }
	t.Cleanup(func() { onRetentionApplied = previous })
	served := startServe(t, "--store-dir", dir)
	<-applied
	served.closeStdin()
	if code := <-served.exit; code != exitOK {
		t.Fatalf("serve exit %d", code)
	}
	want := "process records: 0 confirmed orphan process(es), 1 unproven, 0 incomplete record(s)"
	if got := served.stderr.String(); strings.Count(got, want) != 1 {
		t.Fatalf("stderr %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, orphanRun, "processes.jsonl")); err != nil {
		t.Fatal(err)
	}
}
