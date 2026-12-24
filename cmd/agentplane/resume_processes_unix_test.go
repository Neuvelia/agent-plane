//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/run"
	agentruntime "agentplane/internal/runtime"
	"agentplane/internal/store"
)

// F3.4 O6: the resume preconditions on processes and the continued record, over
// real processes. There is no resume command yet, so the parts are composed as
// T4b-2 will compose them.

// runFiles are the event log and the process record of a run; "" for a missing
// file.
func runFiles(t *testing.T, dir, id string) [2]string {
	t.Helper()
	var out [2]string
	for i, name := range []string{"events.jsonl", "processes.jsonl"} {
		data, err := os.ReadFile(filepath.Join(dir, id, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		out[i] = string(data)
	}
	return out
}

// requireResumeRefused attempts the resume and requires the refusal to leave both
// files as they were.
func requireResumeRefused(t *testing.T, s store.Store, id string, code resume.Code, retry ...string) *resume.Refusal {
	t.Helper()
	before := runFiles(t, s.Dir, id)
	_, err := attemptResume(t, s, id, agentruntime.Options{}, nil, retry...)
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
	if after := runFiles(t, s.Dir, id); after != before {
		t.Fatalf("a refusal changed the run: %q", after)
	}
	return refusal
}

func warningCodes(warnings []resume.Warning) (codes []resume.WarningCode) {
	for _, w := range warnings {
		codes = append(codes, w.Code)
	}
	return codes
}

func appendTorn(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestKillNineOrphanRefusesResumeUntilItIsTerminated(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir, "--resumable")
	pid := h.await(t, nil)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	runner.kill()
	appendTorn(t, filepath.Join(dir, id, "events.jsonl"), `{"schema_ver`)
	appendTorn(t, filepath.Join(dir, id, "processes.jsonl"), `{"type":"end`)
	s := store.Store{Dir: dir}

	refusal := requireResumeRefused(t, s, id, resume.CodeOrphanAlive, "held")
	command := "`agentplane runs orphans " + id + " --terminate`"
	if !slices.Equal(refusal.PIDs, []int{pid}) || !strings.Contains(refusal.Detail, command) || strings.Contains(refusal.Detail, dir) {
		t.Fatalf("%+v", refusal)
	}
	if code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errOut)
	}

	prepared, err := prepareResume(t, s, id, agentruntime.Options{}, nil, "held")
	if err != nil {
		t.Fatal(err)
	}
	// The torn line of the record is one that was dropped.
	if got := warningCodes(prepared.warnings); !slices.Equal(got, []resume.WarningCode{resume.WarnRecordIncomplete}) {
		t.Fatalf("warnings %v", got)
	}
	done := make(chan struct{})
	var result run.Result
	go func() {
		defer close(done)
		result, err = prepared.run()
	}()
	again := h.await(t, done)
	requireSecondSegment(t, s, id, again)
	h.open(t)
	<-done
	if err != nil || result.PersistError != nil || result.State != run.RunSucceeded || prepared.stderr.Len() != 0 {
		t.Fatalf("%v %v %s %q", err, result.PersistError, result.State, prepared.stderr)
	}
	// The damaged line of the first segment keeps the record.
	segments, err := s.ReadProcesses(id)
	if err != nil || len(segments) != 2 || !segments[1].Closed || !segments[1].Complete {
		t.Fatalf("%+v %v", segments, err)
	}
}

// requireSecondSegment reads the record while the resumed node runs.
func requireSecondSegment(t *testing.T, s store.Store, id string, pid int) {
	t.Helper()
	segments := awaitSegment(t, s, id, pid)
	if len(segments) != 2 || segments[1].Runner == nil || segments[1].Runner.PID != os.Getpid() {
		t.Fatalf("segments %+v", segments)
	}
	first, second := segments[0].Entries, segments[1].Entries
	if len(first) == 0 || len(second) != 1 || second[0].Number != first[len(first)-1].Number+1 || second[0].NodeID != "held" {
		t.Fatalf("entries %+v then %+v", first, second)
	}
}

// A CLI run whose log failed keeps executing with its lock free. The log fails
// at the node_started of b, while a runs: a resumable run starts nothing more.
func TestRunThatLostItsLogRefusesResumeUntilItEnds(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	mark := filepath.Join(t.TempDir(), "held")
	script := "if [ ! -e '" + mark + "' ]; then : > '" + mark + "'; " + h.script() + "; fi"
	graph := "schema_version: 0\nid: lost-log\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " +
		strconv.Quote(script) + "]}\n  b:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"true\"]}\nedges: []\noutputs: {}\n"
	failed := failResumableLogAt(t, "b", events.NodeStarted, nil)
	running := startRun(t, "run", graphFile(t, graph), "--store-dir", dir, "--resumable", "--max-concurrency", "2")
	h.await(t, running.done)
	id := onlyRunID(t, dir)
	awaitSignal(t, failed)
	s := store.Store{Dir: dir}

	refusal := requireResumeRefused(t, s, id, resume.CodeRunnerAlive, "a")
	if !slices.Equal(refusal.PIDs, []int{os.Getpid()}) {
		t.Fatalf("%+v", refusal)
	}
	h.open(t)
	running.wait(t)

	prepared, err := prepareResume(t, s, id, agentruntime.Options{}, nil, "a")
	if err != nil {
		t.Fatal(err)
	}
	// Nothing was left, so the runner removed its record.
	if got := warningCodes(prepared.warnings); !slices.Equal(got, []resume.WarningCode{resume.WarnNoRecord}) {
		t.Fatalf("warnings %v", got)
	}
	if result, err := prepared.run(); err != nil || result.State != run.RunSucceeded {
		t.Fatalf("%v %s", err, result.State)
	}
	requireNoRecord(t, dir, id)
}

// spawnOnce is a node that leaves a background child behind the first time.
func spawnOnce(t *testing.T, h hold) string {
	t.Helper()
	mark := filepath.Join(t.TempDir(), "spawned")
	script := "if [ -e '" + mark + "' ]; then exit 0; fi; : > '" + mark + "'; " +
		"/bin/sh -c \"" + strings.ReplaceAll(blockOn(h.release), "$", "\\$") + "\" >/dev/null 2>&1 &"
	return "schema_version: 0\nid: record-background\ninputs: {}\nnodes:\n  spawn:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " + strconv.Quote(script) + "]}\nedges: []\noutputs: {}\n"
}

// `serve` cancels a run whose log failed and closes its record, so the run can
// be resumed while that server lives.
func TestRunThatServeClosedAfterALogFailureIsResumableWhileServeLives(t *testing.T) {
	h, closed := newHold(t), make(chan struct{})
	failResumableLogAt(t, "spawn", events.NodeFinished, closed)
	served := startServe(t, "--resumable")
	id := postRun(t, served, graphFile(t, spawnOnce(t, h)))
	awaitSignal(t, closed)
	s := store.Store{Dir: served.dir}

	prepared, err := prepareResume(t, s, id, agentruntime.Options{}, nil, "spawn")
	if err != nil {
		t.Fatal(err)
	}
	// The first process marked its own segment incomplete when its log failed.
	if got := warningCodes(prepared.warnings); !slices.Equal(got, []resume.WarningCode{resume.WarnLeaderGone, resume.WarnRecordIncomplete}) {
		t.Fatalf("warnings %v", got)
	}
	if result, err := prepared.run(); err != nil || result.State != run.RunSucceeded {
		t.Fatalf("%v %s", err, result.State)
	}
	// The child the first process left keeps the record.
	segments, err := s.ReadProcesses(id)
	if err != nil || len(segments) != 2 || !segments[0].Closed || !segments[1].Closed {
		t.Fatalf("%+v %v", segments, err)
	}
	h.open(t)
}

// What still reads as a live runner: a record that could not be closed, here
// because another holder kept the run lock all the time Close tried for it.
func TestRecordThatCouldNotBeClosedReadsAsALiveRunner(t *testing.T) {
	s := store.Store{Dir: t.TempDir()}
	writer := recordingWriter(s, []byte("schema_version: 0\n"), nil)
	t.Cleanup(func() { _ = writer.Close() })
	storeEvent(t, writer, orphanRun, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	writer.Processes().Recorder(store.ProcessShell, "a").Starting() // never ends
	if err := writer.Append(events.Event{}); err == nil {
		t.Fatal("the log did not fail")
	}
	locked, err := s.LockProcessRecord(orphanRun)
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	reopening, err := s.Reopen(orphanRun)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopening.Close() }()
	facts, err := resumeProcessFacts(context.Background(), newProcessReporter(s), reopening, commandProcessGroups)
	if err != nil || !slices.Contains(facts.Findings, resume.ProcessFinding{Kind: resume.FindingLiveRunner, PID: os.Getpid()}) {
		t.Fatalf("%+v %v", facts, err)
	}
}

// A record that cannot be continued changes nothing about the resumed run.
func TestResumeOutcomeDoesNotDependOnTheRecord(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, plant := range map[string]func(string) error{
		"symlink":   func(path string) error { return os.Symlink(target, path) },
		"directory": func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			s, work, id := resumableStored(t, "", exitOK)
			cutLog(t, s, id, events.NodeStarted, "b")
			if err := plant(filepath.Join(s.Dir, id, "processes.jsonl")); err != nil {
				t.Fatal(err)
			}
			prepared, err := prepareResume(t, s, id, agentruntime.Options{}, nil, "b")
			if err != nil {
				t.Fatal(err)
			}
			result, err := prepared.run()
			if err != nil || result.PersistError != nil || result.State != run.RunSucceeded || lastOutput(result) != "j>a>b>d" {
				t.Fatalf("%v %s", err, result.State)
			}
			if !slices.Equal(warningCodes(prepared.warnings), []resume.WarningCode{resume.WarnRecordUnreadable}) ||
				bytes.Count(prepared.stderr.Bytes(), []byte("process record of run "+id+" was left as it is")) != 1 || counts(t, work)["b"] != 2 {
				t.Fatalf("%+v %q", prepared.warnings, prepared.stderr)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
				t.Fatalf("%q %v", data, err)
			}
		})
	}
}

// awaitSegment is awaitRunning for a record of several segments: it returns them
// once the last one has the started line of pid. It reads again on a ticker.
func awaitSegment(t *testing.T, s store.Store, id string, pid int) []store.ProcessSegment {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		segments, err := s.ReadProcesses(id)
		if err == nil && len(segments) > 0 && slices.ContainsFunc(segments[len(segments)-1].Entries, func(e store.ProcessEntry) bool {
			return e.Identity != nil && e.Identity.PID == pid
		}) {
			return segments
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("no started line for pid %d: %+v %v", pid, segments, err)
		}
	}
}

// failResumableLogAt is failLogAt for resumable runs, at the event of one node;
// the returned channel gets a value once the log has failed.
func failResumableLogAt(t *testing.T, node string, at events.Type, closed chan struct{}) <-chan struct{} {
	t.Helper()
	failed := make(chan struct{}, 1)
	old := newResumablePersister
	newResumablePersister = func(s store.Store, launch resumableRun) resumablePersister {
		writer := s.NewResumableWriter(launch.graph, launch.manifest, launch.inputs)
		return failingLog{Writer: writer, at: at, node: node, closed: closed, failed: failed}
	}
	t.Cleanup(func() { newResumablePersister = old })
	return failed
}

func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(hangGuard):
		t.Fatal("the awaited signal did not come")
	}
}

// A record that exists and cannot be read stops the resume: once it can be read
// again, it names the living orphan.
func TestUnreadableRecordStopsAResumeNextToAnOrphan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0")
	}
	dir, h := t.TempDir(), newHold(t)
	s, id, pid := crashedWithOrphan(t, dir, h)
	path := filepath.Join(dir, id, "processes.jsonl")
	before := runFiles(t, dir, id)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	_, err := attemptResume(t, s, id, agentruntime.Options{}, nil, "held")
	var refusal *resume.Refusal
	if !errors.Is(err, fs.ErrPermission) || errors.As(err, &refusal) || strings.Contains(err.Error(), dir) {
		t.Fatalf("err = %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if after := runFiles(t, dir, id); after != before {
		t.Fatalf("the run changed: %q", after)
	}
	if got := requireResumeRefused(t, s, id, resume.CodeOrphanAlive, "held"); !slices.Equal(got.PIDs, []int{pid}) {
		t.Fatalf("%+v", got)
	}
}

// A runner that cannot open the record leaves it as it is, so that the orphan of
// the earlier runner can still be found and stopped.
func TestRecordAResumedRunnerCannotOpenStillServesTerminate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a file of mode 0400")
	}
	dir, h := t.TempDir(), newHold(t)
	s, id, pid := crashedWithOrphan(t, dir, h)
	path := filepath.Join(dir, id, "processes.jsonl")
	before := runFiles(t, dir, id)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	// The planner refuses next to the orphan, so the writer is driven alone.
	reopening, err := s.Reopen(id)
	if err != nil {
		t.Fatal(err)
	}
	log := reopening.Record.Events
	writer, stderr := reopening.DeferredWriter(), &bytes.Buffer{}
	recordProcesses(writer, stderr)
	last := log[len(log)-1]
	resumed := last
	resumed.Type, resumed.Sequence, resumed.NodeID, resumed.NodeRunID, resumed.AttemptID = events.RunResumed, last.Sequence+1, "", "", ""
	resumed.Payload = events.RunResumedPayload{RuntimeVersion: "test", Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}}
	if err := errors.Join(writer.Append(resumed), writer.Close()); err != nil {
		t.Fatal(err)
	}
	if got := runFiles(t, dir, id)[1]; got != before[1] || !strings.Contains(stderr.String(), "was left as it is") {
		t.Fatalf("record %q, stderr %q", got, stderr)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", dir)
	if code != exitOK || !strings.Contains(out, strconv.Itoa(pid)) {
		t.Fatalf("code=%d %s %s", code, out, errOut)
	}
}

// crashedWithOrphan is a resumable run whose runner was killed while its node
// held a process.
func crashedWithOrphan(t *testing.T, dir string, h hold) (store.Store, string, int) {
	t.Helper()
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir, "--resumable")
	pid := h.await(t, nil)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	runner.kill()
	return store.Store{Dir: dir}, id, pid
}
