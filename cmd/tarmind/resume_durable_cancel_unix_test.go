//go:build linux || darwin

package main

import (
	"encoding/json"
	"net/http"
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

// F3.3 T7, F3.4 D2: a run cancel recorded before the runner was killed is a
// durable fact, proven over real processes. The planner and the finishing
// runtime have their own tests; these prove that the parts meet.

// signalMode makes TestInterruptibleCrashHelperProcess run the CLI.
const signalMode = "signals"

// TestInterruptibleCrashHelperProcess is TestCrashHelperProcess with the signal
// handling of main, for a runner that a test interrupts.
func TestInterruptibleCrashHelperProcess(_ *testing.T) {
	if os.Getenv(crashHelperEnv) != signalMode {
		return
	}
	os.Exit(runInterruptible(helperArgs()))
}

func runInterruptible(args []string) int {
	signals, reset, stop := notifyInterrupts()
	defer stop()
	ctx, cancel := interruptContext(signals, reset)
	defer cancel(nil)
	return runCommand(ctx, args, os.Stdout, os.Stderr)
}

func startInterruptible(t *testing.T, args ...string) *crashChild {
	t.Helper()
	return startCrashChild(t, "TestInterruptibleCrashHelperProcess", signalMode, false, args...)
}

func (c *crashChild) interrupt(t *testing.T) {
	t.Helper()
	if err := c.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
}

// longGrace keeps a cancelled runner waiting for its stubborn node, so that it
// is certainly still there when the test kills it.
const longGrace = "10m"

// stubbornHold ignores SIGTERM before it says that it runs.
func stubbornHold(h hold) string { return "trap '' TERM; " + h.script() }

// cancelDoc is a -> b -> d with one execution counter per node in work. b runs
// script after counting.
func cancelDoc(work, script string) string {
	node := func(id, config string) string {
		return "  " + id + ":\n    type: shell\n" + config + "    outputs: {stdout: {type: string}}\n"
	}
	shell := func(id, then string) string {
		return "    config: {command: /bin/sh, args: [-c, " + quote("echo ran >> "+work+"/"+id+"; "+then) + "]}\n"
	}
	in := "    inputs: {upstream: {type: string, required: true}}\n"
	return "schema_version: 0\nid: durable-cancel\ninputs: {}\nnodes:\n" +
		node("a", shell("a", "printf x")) + node("b", in+shell("b", script)) + node("d", in+shell("d", "printf y")) +
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.upstream}\n  - {from: b.outputs.stdout, to: d.inputs.upstream}\noutputs: {}\n"
}

// awaitCancelRequest returns once the log holds a cancel_requested of scope. The
// runner is another process, so the file is read again on a ticker.
func awaitCancelRequest(t *testing.T, s store.Store, id, scope string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		if slices.ContainsFunc(cancelRequests(t, s, id), func(p events.CancelRequestedPayload) bool { return p.Scope == scope }) {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("no %s-scoped cancel_requested", scope)
		}
	}
}

func cancelRequests(t *testing.T, s store.Store, id string) (requests []events.CancelRequestedPayload) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range record.Events {
		if p, ok := e.Payload.(events.CancelRequestedPayload); ok {
			requests = append(requests, p)
		}
	}
	return requests
}

// stopLeftovers stops what a killed runner left and returns once it is gone.
func stopLeftovers(t *testing.T, s store.Store, id string) {
	t.Helper()
	code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--cancel-grace", "100ms", "--store-dir", s.Dir)
	if code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	awaitRecordedEnd(t, s.Dir)
}

// appendedByResume describes what the last resume appended.
func appendedByResume(t *testing.T, s store.Store, id string) []string {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var described []string
	for _, e := range record.Events {
		text := string(e.Type)
		if e.NodeID != "" {
			text += " " + e.NodeID
		}
		switch p := e.Payload.(type) {
		case events.RunResumedPayload:
			described = nil
		case events.NodeFinishedPayload:
			text += " " + p.Status + " " + p.Reason
		case events.NodeTerminatedPayload:
			text += " " + p.Status
		case events.RunFinishedPayload:
			text += " " + p.Status + " " + p.Reason
		}
		described = append(described, text)
	}
	return described
}

// requireCancelledByResume holds a finished run to the one recorded cancel:
// the last resume only ended the open node b and the pending nodes behind it.
func requireCancelledByResume(t *testing.T, s store.Store, id, reason string, pending ...string) {
	t.Helper()
	want := []string{"run_resumed", "node_finished b cancelled " + reason}
	for _, node := range pending {
		want = append(want, "node_terminated "+node+" cancelled")
	}
	want = append(want, "run_finished cancelled "+reason)
	if got := appendedByResume(t, s, id); !slices.Equal(got, want) {
		t.Fatalf("appended %v, want %v", got, want)
	}
	requests := cancelRequests(t, s, id)
	if len(requests) != 1 || requests[0].Scope != events.CancelScopeRun || requests[0].Reason != reason {
		t.Fatalf("cancel_requested %+v, want exactly one of the run with %s", requests, reason)
	}
}

func requireExecutions(t *testing.T, work string, a, b, d int) {
	t.Helper()
	if got := counts(t, work); got["a"] != a || got["b"] != b || got["d"] != d {
		t.Fatalf("executions = %v, want a=%d b=%d d=%d", got, a, b, d)
	}
}

// interruptAndKill interrupts a runner and kills it between its recorded run
// cancel and the end of its stubborn node.
func interruptAndKill(t *testing.T, s store.Store, id string, runner *crashChild) {
	t.Helper()
	runner.interrupt(t)
	awaitCancelRequest(t, s, id, events.CancelScopeRun)
	runner.kill()
}

// startHeld starts `run --resumable` of doc and returns once its held node runs
// and is in the process record.
func startHeld(t *testing.T, h hold, doc string, extra ...string) (*crashChild, store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	args := append([]string{"run", graphFile(t, doc), "--store-dir", dir, "--resumable", "--cancel-grace", longGrace}, extra...)
	runner := startInterruptible(t, args...)
	pid := h.await(t, nil)
	s, id := store.Store{Dir: dir}, onlyRunID(t, dir)
	awaitRecorded(t, s, id, pid)
	return runner, s, id
}

// Ctrl+C, then kill -9 before the node ended: the resume is refused while the
// node's process lives, and afterwards only ends the run.
func TestResumeAfterRunCancelRequestedStartsNoNode(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	runner, s, id := startHeld(t, h, cancelDoc(work, stubbornHold(h)))
	interruptAndKill(t, s, id, runner)

	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeOrphanAlive, message: "--terminate"})
	stopLeftovers(t, s, id)
	h.open(t) // a node that is wrongly started ends at once instead of hanging
	code, document, errout := resumeJSON(t, s, id)
	if code != exitInterrupted || document.Status != "cancelled" || !slices.Contains(warningNames(document), warnFinishOnly) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	requireCancelledByResume(t, s, id, events.ReasonInterrupt, "d")
	requireExecutions(t, work, 1, 1, 0)
}

// A cancel that only the second process recorded counts like one of the first.
func TestResumeHonoursACancelRecordedByTheResumedProcess(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	runner, s, id := startHeld(t, h, cancelDoc(work, stubbornHold(h)))
	runner.kill()
	stopLeftovers(t, s, id)

	second := startInterruptible(t, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "b")
	awaitRecorded(t, s, id, h.await(t, nil))
	interruptAndKill(t, s, id, second)
	stopLeftovers(t, s, id)
	h.open(t) // a node that is wrongly started ends at once instead of hanging

	code, document, errout := resumeJSON(t, s, id)
	if code != exitInterrupted || document.Status != "cancelled" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	requireCancelledByResume(t, s, id, events.ReasonInterrupt, "d")
	requireExecutions(t, work, 1, 2, 0)
	if record, err := s.Read(id); err != nil || record.Summary.ResumeCount != 2 {
		t.Fatalf("%+v %v", record.Summary, err)
	}
}

// cancelledServe is a run that `serve --resumable` was asked to cancel through
// the API and that was killed before its node b ended. A human node h and d
// wait behind b.
func cancelledServe(t *testing.T) (store.Store, string, string) {
	t.Helper()
	work, dir, h := t.TempDir(), t.TempDir(), newHold(t)
	doc := strings.Replace(cancelDoc(work, stubbornHold(h)), "  d:\n",
		"  h:\n    type: human\n    inputs: {upstream: {type: string, required: true}}\n    config: {prompt: \"ship?\", context_inputs: [upstream]}\n    outputs: {decision: {type: string, required: true}}\n  d:\n", 1)
	doc = strings.Replace(doc, "{from: b.outputs.stdout, to: d.inputs.upstream}",
		"{from: b.outputs.stdout, to: h.inputs.upstream}\n  - {from: h.outputs.decision, to: d.inputs.upstream}", 1)
	child, served := serveChild(t, dir, "--cancel-grace", longGrace)
	status, body := served.call(t, "POST", "/runs", `{"graph_path":`+quote(graphFile(t, doc))+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	s := store.Store{Dir: dir}
	awaitRecorded(t, s, started.RunID, h.await(t, nil))
	if status, body := served.call(t, "POST", "/runs/"+started.RunID+"/cancel", ""); status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	awaitCancelRequest(t, s, started.RunID, events.CancelScopeRun)
	child.kill()
	stopLeftovers(t, s, started.RunID)
	h.open(t) // a node that is wrongly started ends at once instead of hanging
	return s, work, started.RunID
}

// No flag brings a cancelled run back: the command says so and ends the run.
func TestResumeFlagsDoNotReviveAUserCancelledRun(t *testing.T) {
	t.Parallel()
	for _, decision := range []string{"--approve", "--reject"} {
		t.Run(decision, func(t *testing.T) {
			s, work, id := cancelledServe(t)
			code, document, errout := resumeJSON(t, s, id, "--retry", "b", decision, "h")
			names := warningNames(document)
			if code != exitInterrupted || document.Status != "cancelled" || !slices.Contains(names, warnFinishOnly) || !slices.Contains(names, warnNoEffect) || !strings.Contains(errout, "have no effect") {
				t.Fatalf("code=%d %+v %s", code, document, errout)
			}
			requireCancelledByResume(t, s, id, events.ReasonUserCancel, "d", "h")
			requireExecutions(t, work, 1, 1, 0)
		})
	}
}

func TestResumeAPIFinishesAUserCancelledRun(t *testing.T) {
	s, work, id := cancelledServe(t)
	served := serveStore(t, s)
	answer := postResume(t, served, id, `{"retry":["b"],"approve":["h"]}`)
	if answer.status != http.StatusAccepted || !hasWarning(answer.Warnings, warnFinishOnly) || !hasWarning(answer.Warnings, warnNoEffect) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id)
	requireCancelledByResume(t, s, id, events.ReasonUserCancel, "d", "h")
	requireExecutions(t, work, 1, 1, 0)
}

// A node timeout is not a cancel of the run: its node stays uncertain, and a
// retry has the whole node limit again.
func TestResumeAfterNodeCancelRequestedNeedsRetry(t *testing.T) {
	t.Parallel()
	const limit = 3
	work, h := t.TempDir(), newHold(t)
	mark := filepath.Join(t.TempDir(), "started")
	script := "if [ -e " + mark + " ]; then exec /bin/sleep 60; fi; : > " + mark + "; " + stubbornHold(h)
	doc := strings.Replace(cancelDoc(work, script), "  b:\n    type: shell\n", "  b:\n    type: shell\n    timeout_seconds: "+strconv.Itoa(limit)+"\n", 1)
	runner, s, id := startHeld(t, h, doc)
	awaitCancelRequest(t, s, id, events.CancelScopeNode)
	runner.kill()
	stopLeftovers(t, s, id)

	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeUncertainNodes, message: "b"})
	began := time.Now()
	if code, document, errout := resumeJSON(t, s, id, "--retry", "b"); code != exitRun || document.Status != "failed" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	// Measured here, not read from the log: a recorded duration follows the wall
	// clock, which may step back.
	if took := time.Since(began); took < limit*time.Second {
		t.Fatalf("the retry ended after %s, before its node limit", took)
	}
	requireExecutions(t, work, 1, 2, 0)
	for _, request := range cancelRequests(t, s, id) {
		if request.Scope != events.CancelScopeNode {
			t.Fatalf("cancel_requested %+v", request)
		}
	}
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	finished := recordedOf(t, s, id, events.NodeFinished)
	last, ok := finished[len(finished)-1].Payload.(events.NodeFinishedPayload)
	if !ok || last.Reason != events.ReasonNodeTimeout || record.Summary.Status != "failed" {
		t.Fatalf("%+v %+v", last, record.Summary)
	}
}

// The run limit ends while a node of a resumed run executes, and that runner is
// killed too: the recorded run_timeout cancel is final.
func TestResumeAfterTheRunLimitEndedInAResumedProcess(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	runner, s, id := startHeld(t, h, cancelDoc(work, stubbornHold(h)), "--run-timeout", "1h")
	runner.kill()
	stopLeftovers(t, s, id)
	// The first process ran for all but a few seconds of the hour.
	setSegmentTimes(t, s, id, time.Hour-8*time.Second)

	second := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "runs", "resume", id, "--store-dir", s.Dir, "--retry", "b")
	awaitRecorded(t, s, id, h.await(t, nil))
	awaitCancelRequest(t, s, id, events.CancelScopeRun)
	second.kill()
	stopLeftovers(t, s, id)
	h.open(t) // a node that is wrongly started ends at once instead of hanging

	code, document, errout := resumeJSON(t, s, id, "--retry", "b")
	if code != exitRunTimeout || document.Status != "cancelled" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	requireCancelledByResume(t, s, id, events.ReasonRunTimeout, "d")
	requireExecutions(t, work, 1, 2, 0)
}
