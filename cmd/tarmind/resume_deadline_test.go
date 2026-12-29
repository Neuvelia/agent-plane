//go:build linux || darwin

package main

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T7, F3.4 D4: the run deadline after a restart, through the command and
// the route. A crash is a cut log, and the recorded timestamps say how long each
// process ran, so nothing here waits or depends on the wall clock.

// setSegmentTimes rewrites the log so that its i-th process segment ran for
// ran[i]. The segments start a day apart: time between processes must not
// count.
func setSegmentTimes(t *testing.T, s store.Store, id string, ran ...time.Duration) {
	t.Helper()
	stamp := regexp.MustCompile(`"timestamp":"[^"]*"`)
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		lines := strings.SplitAfter(strings.TrimSuffix(log, "\n"), "\n")
		segment := -1
		for i, line := range lines {
			if strings.Contains(line, `"type":"run_started"`) || strings.Contains(line, `"type":"run_resumed"`) {
				segment++
			}
			last := i == len(lines)-1 || strings.Contains(lines[i+1], `"type":"run_resumed"`)
			at := time.Date(2026, 1, 1+segment, 0, 0, 0, 0, time.UTC)
			if last {
				at = at.Add(ran[segment])
			}
			lines[i] = stamp.ReplaceAllLiteralString(line, `"timestamp":"`+at.Format(time.RFC3339Nano)+`"`)
		}
		if segment != len(ran)-1 {
			t.Fatalf("the log has %d segments, %d times given", segment+1, len(ran))
		}
		return strings.TrimSuffix(strings.Join(lines, ""), "\n") + "\n"
	})
}

// dropLines removes the last n events, as if the runner died before them.
func dropLines(t *testing.T, s store.Store, id string, n int) {
	t.Helper()
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		lines := strings.SplitAfter(log, "\n")
		return strings.Join(lines[:len(lines)-1-n], "")
	})
}

// limitedRun is a -> b -> d with a graph limit, run with --run-timeout and cut
// while b was running.
func limitedRun(t *testing.T, graphSeconds, flag string) (store.Store, string, string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	work, dir := t.TempDir(), t.TempDir()
	doc := cancelDoc(work, "printf x") + "limits: {run_timeout_seconds: " + graphSeconds + "}\n"
	code, out, errout := cli(t, "run", graphFile(t, doc), "--store-dir", dir, "--resumable", "--run-timeout", flag)
	if code != exitOK {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errout)
	}
	id, _ := onlyRun(t, dir)
	s := store.Store{Dir: dir}
	cutLog(t, s, id, events.NodeStarted, "b")
	return s, work, id
}

func requireRunTimeoutEnd(t *testing.T, s store.Store, id string) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	last := record.Events[len(record.Events)-1]
	finished, ok := last.Payload.(events.RunFinishedPayload)
	if !ok || finished.Status != "cancelled" || finished.Reason != events.ReasonRunTimeout || finished.DurationMS < 0 {
		t.Fatalf("last event %s %+v", last.Type, last.Payload)
	}
	resumed := lastResumed(record.Events)
	for _, e := range record.Events {
		if e.Type == events.NodeStarted && e.Sequence > resumed {
			t.Fatalf("node %s started after the limit was used up", e.NodeID)
		}
	}
}

func lastResumed(log []events.Event) (sequence uint64) {
	for _, e := range log {
		if e.Type == events.RunResumed {
			sequence = e.Sequence
		}
	}
	return sequence
}

// The shorter of the graph's limit and the recorded flag holds over three
// processes, and no resume gives any of it back.
func TestResumeRunLimitIsTheShorterAndIsNeverReset(t *testing.T) {
	for name, c := range map[string]struct{ graph, flag string }{
		"the graph is shorter": {"3600", "3h"},
		"the flag is shorter":  {"10800", "1h"},
	} {
		t.Run(name, func(t *testing.T) {
			s, work, id := limitedRun(t, c.graph, c.flag)
			setSegmentTimes(t, s, id, 25*time.Minute)
			if code, _, errout := resumeCLI(t, s, id, "--retry", "b", "--run-timeout", "9h"); code != exitUsage {
				t.Fatalf("a resume took --run-timeout: %d %s", code, errout)
			}
			if code, out, errout := resumeCLI(t, s, id, "--retry", "b"); code != exitOK {
				t.Fatalf("code=%d %s %s", code, out, errout)
			}
			// The second process dies while d runs.
			cutLog(t, s, id, events.NodeStarted, "d")
			setSegmentTimes(t, s, id, 25*time.Minute, 25*time.Minute)
			if code, out, errout := resumeCLI(t, s, id, "--retry", "d"); code != exitOK {
				t.Fatalf("50m of 1h: code=%d %s %s", code, out, errout)
			}
			dropLines(t, s, id, 2) // node_finished d and run_finished
			setSegmentTimes(t, s, id, 25*time.Minute, 25*time.Minute, 15*time.Minute)
			before := counts(t, work)

			code, document, errout := resumeJSON(t, s, id, "--retry", "d")
			if code != exitRunTimeout || document.Status != "cancelled" {
				t.Fatalf("code=%d %+v %s", code, document, errout)
			}
			requireRunTimeoutEnd(t, s, id)
			if after := counts(t, work); after["d"] != before["d"] || after["b"] != before["b"] {
				t.Fatalf("executions %v, before %v", after, before)
			}
		})
	}
}

// Recorded timestamps are untrusted. However far off they are, the resume gives
// the run its full limit at most and ends it without overflowing.
func TestResumeWithHostileTimestamps(t *testing.T) {
	const past, future = "0001-01-01T00:00:00Z", "9999-12-31T23:59:59Z"
	for name, c := range map[string]struct {
		started, last string
		code          int
		status        string
	}{
		"started in the far past":         {past, "2026-01-01T00:00:00Z", exitRunTimeout, "cancelled"},
		"ended in the far future":         {"2026-01-01T00:00:00Z", future, exitRunTimeout, "cancelled"},
		"the whole range":                 {past, future, exitRunTimeout, "cancelled"},
		"the clock stepped back":          {future, past, exitOK, "succeeded"},
		"started and ended in the future": {future, future, exitOK, "succeeded"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, id := limitedRun(t, "3600", "2h")
			setEnds(t, s, id, c.started, c.last)
			code, document, errout := resumeJSON(t, s, id, "--retry", "b")
			if code != c.code || document.Status != c.status {
				t.Fatalf("code=%d %+v %s", code, document, errout)
			}
			if c.code == exitRunTimeout {
				requireRunTimeoutEnd(t, s, id)
			}
		})
	}
}

// setEnds sets the timestamp of the first and of the last event.
func setEnds(t *testing.T, s store.Store, id, started, last string) {
	t.Helper()
	startedAt(t, s, id, started)
	stamp := regexp.MustCompile(`"timestamp":"[^"]*"`)
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		all := stamp.FindAllStringIndex(log, -1)
		at := all[len(all)-1]
		return log[:at[0]] + `"timestamp":"` + last + `"` + log[at[1]:]
	})
}

// The route restores the recorded cap and counts the time of the earlier
// processes as the command does.
func TestResumeAPIEndsARunWhoseLimitIsUsedUp(t *testing.T) {
	s, work, id := limitedRun(t, "10800", "1h")
	setSegmentTimes(t, s, id, 2*time.Hour)
	served := serveStore(t, s)
	before := counts(t, work)
	answer := postResume(t, served, id, `{}`)
	if answer.status != http.StatusAccepted || !hasWarning(answer.Warnings, warnFinishOnly) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id)
	requireRunTimeoutEnd(t, s, id)
	if after := counts(t, work); after["b"] != before["b"] || after["d"] != before["d"] {
		t.Fatalf("executions %v, before %v", after, before)
	}
}
