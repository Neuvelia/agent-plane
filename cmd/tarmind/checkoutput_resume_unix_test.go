//go:build linux || darwin

package main

import (
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// A SIGHUP while the check is still running seals its output without a verdict.
// The new process gets the capture setting only from the launch manifest.
//
// roadmap: F3.5a-AC7, F3.5a-AC8
func TestCheckOutputSurvivesHangupAndRetry(t *testing.T) {
	held := newHold(t)
	check := "if [ ! -e started ]; then : >started; printf partial; printf interrupted >&2; " +
		held.script() + "; exit 1; fi; printf complete; printf retried >&2"
	history := store.Store{Dir: t.TempDir()}
	live := startCommand(t, nil, "run", checkGraph(t, check, ""), "--resumable", "--keep-check-output", "--store-dir", history.Dir)
	held.await(t, nil)
	live.signal(t, syscall.SIGHUP)
	live.requireExit(t, exitInterrupted)
	id := onlyRunID(t, history.Dir)
	requireInterrupted(t, history, id)
	before := storedEvents(t, history, id)
	if len(gateChecks(before)) != 0 || position(before, events.RunInterrupted, "") < 0 {
		t.Fatal("expected an interruption without a check verdict")
	}
	assertArtifactsPrecede(t, before, events.AttemptFinished)
	previous := checkOutputArtifacts(before)
	if len(previous) != 2 {
		t.Fatalf("interrupted check recorded %d streams", len(previous))
	}
	run := checkOutputRun{history.Dir, id}
	run.requireStreams(t, previous, "partial", "interrupted")
	code, resumed := resumeChild(t, history, id, "--retry", "fix")
	if code != exitOK || resumed.Status != "succeeded" || resumed.RunID != id {
		t.Fatalf("retry exit %d, status %s, error %+v", code, resumed.Status, resumed.Error)
	}
	after := resumedEvents(t, history, id)
	next := checkOutputArtifacts(after)
	if len(gateChecks(after)) != 1 || len(next) != 2 || previous[0].AttemptID == next[0].AttemptID || previous[0].NodeRunID == next[0].NodeRunID {
		t.Fatal("expected one new check with its own attempt and both streams")
	}
	assertArtifactsPrecede(t, after, events.GateCheck)
	run.requireStreams(t, next, "complete", "retried")
	run.requireStreams(t, previous, "partial", "interrupted")
}

type checkOutputRun struct{ dir, id string }

func (r checkOutputRun) requireStreams(t *testing.T, recorded []events.Event, stdout, stderr string) {
	t.Helper()
	want := map[events.Stream]string{events.Stdout: stdout, events.Stderr: stderr}
	for _, e := range recorded {
		if e.NodeID != "fix" || e.AttemptID == "" || e.AttemptID != recorded[0].AttemptID || e.NodeRunID != recorded[0].NodeRunID {
			t.Fatalf("unexpected producer %s/%s/%s", e.NodeID, e.NodeRunID, e.AttemptID)
		}
		payload := e.Payload.(events.ArtifactRecordedPayload)
		expected, ok := want[payload.Stream]
		if !ok || string(readArtifact(t, r.dir, r.id, payload)) != expected {
			t.Fatalf("unexpected %s output for %s", payload.Stream, e.AttemptID)
		}
		delete(want, payload.Stream)
	}
}
