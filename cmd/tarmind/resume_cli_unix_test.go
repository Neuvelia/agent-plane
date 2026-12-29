//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T4b-2: `runs resume` over real processes.

// heldRun is a resumable run whose runner was killed while its node held a
// process.
func heldRun(t *testing.T) (store.Store, hold, string, int) {
	t.Helper()
	h := newHold(t)
	s, id, pid := crashedWithOrphan(t, t.TempDir(), h)
	return s, h, id, pid
}

// Both process refusals come from the command itself, and the resumed runner
// writes the second segment of the record.
func TestRunsResumeNextToAnOrphan(t *testing.T) {
	s, h, id, pid := heldRun(t)
	appendTorn(t, filepath.Join(s.Dir, id, "processes.jsonl"), `{"type":"end`)
	before := runFiles(t, s.Dir, id)

	code, refused, _ := resumeJSON(t, s, id, "--retry", "held")
	if code != exitRun || refused.Error.Code != resume.CodeOrphanAlive || !slices.Equal(refused.Error.PIDs, []int{pid}) {
		t.Fatalf("code=%d %+v", code, refused.Error)
	}
	advice := "`tarmind runs orphans " + id + " --terminate --store-dir " + s.Dir + "`"
	if !strings.Contains(refused.Error.Message, advice) {
		t.Fatalf("%q lacks %q", refused.Error.Message, advice)
	}
	if after := runFiles(t, s.Dir, id); after != before {
		t.Fatalf("a refusal changed the run: %q", after)
	}
	if code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", s.Dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}

	running := startRun(t, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "held", "--json")
	requireSecondSegment(t, s, id, h.await(t, running.done))
	h.open(t)
	running.wait(t)
	if running.code != exitOK || !strings.Contains(running.errOut, "warning: record_incomplete: ") ||
		!strings.Contains(running.out, `"warnings":[{"code":"record_incomplete"`) {
		t.Fatalf("code=%d %s %s", running.code, running.out, running.errOut)
	}
}

// A runner that lost its log still executes the run although its lock is free.
func TestRunsResumeNextToALiveRunner(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	graph := "schema_version: 0\nid: lost-log\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: " + h.shell() +
		"\n  b:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"true\"]}\nedges: []\noutputs: {}\n"
	failed := failResumableLogAt(t, "b", events.NodeStarted, nil)
	running := startRun(t, "run", graphFile(t, graph), "--store-dir", dir, "--resumable", "--max-concurrency", "2")
	h.await(t, running.done)
	id := onlyRunID(t, dir)
	awaitSignal(t, failed)
	requireCommandRefused(t, store.Store{Dir: dir}, id, refusalCase{
		args: []string{"--retry", "a"}, exit: exitRun, code: resume.CodeRunnerAlive, message: "pid " + strconv.Itoa(os.Getpid()),
	})
	h.open(t)
	running.wait(t)
}

// awaitRecorded is awaitRunning for a resumed run, whose record has a segment
// for every process: it returns once a segment has the started line of pid.
func awaitRecorded(t *testing.T, s store.Store, id string, pid int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	started := func(e store.ProcessEntry) bool { return e.Identity != nil && e.Identity.PID == pid }
	for {
		segments, err := s.ReadProcesses(id)
		if err == nil && slices.ContainsFunc(segments, func(g store.ProcessSegment) bool { return slices.ContainsFunc(g.Entries, started) }) {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("no started line for pid %d: %v", pid, err)
		}
	}
}

// kill -9 of a resume leaves the run resumable again (FR2, "Failure behavior").
func TestCrashDuringResumeCanBeResumedAgain(t *testing.T) {
	s, h, id, _ := heldRun(t)
	terminate := func() {
		t.Helper()
		if code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", s.Dir); code != exitOK {
			t.Fatalf("code=%d %s %s", code, out, errout)
		}
	}
	terminate()
	resuming := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "held")
	// The process must be in the record before the kill, or --terminate leaves it
	// alone and it takes the line meant for the second resume.
	awaitRecorded(t, s, id, h.await(t, nil))
	resuming.kill()
	terminate()

	running := startRun(t, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "held")
	h.await(t, running.done)
	h.open(t)
	running.wait(t)
	record, err := s.Read(id)
	if err != nil || running.code != exitOK || record.Summary.ResumeCount != 2 || record.Summary.Status != "succeeded" {
		t.Fatalf("code=%d %s: %+v %v", running.code, running.errOut, record.Summary, err)
	}
}

// The first interrupt of a resumed run cancels it, as for `run`.
func TestRunsResumeInterrupted(t *testing.T) {
	s, h, id, _ := heldRun(t)
	if code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", s.Dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	running := startRun(t, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "held")
	h.await(t, running.done)
	running.cancel()
	running.wait(t)
	if running.code != exitInterrupted {
		t.Fatalf("code=%d %s", running.code, running.errOut)
	}
}

// A process record that cannot be read ends the command without a refusal code.
func TestRunsResumeWithAnUnreadableProcessRecord(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0")
	}
	s, _, id, _ := heldRun(t)
	path := filepath.Join(s.Dir, id, "processes.jsonl")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(path, 0o600)
		_ = runCommand(context.Background(), []string{"runs", "orphans", id, "--terminate", "--store-dir", s.Dir}, &strings.Builder{}, &strings.Builder{})
	})
	code, document, _ := resumeJSON(t, s, id, "--retry", "held")
	if code != exitInternal || document.Error.Code != "" || document.Error.Kind != "internal" {
		t.Fatalf("code=%d %+v", code, document.Error)
	}
}
