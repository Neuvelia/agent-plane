package runtime

import (
	"bytes"
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func checkCaptures(t *testing.T, secrets ...string) (*CheckCapture, *CheckCapture) {
	t.Helper()
	r, err := newLogRedactor(secrets)
	if err != nil {
		t.Fatal(err)
	}
	return newCheckCapture(r), newCheckCapture(r)
}

// roadmap: F3.5a-AC1, F3.5a-AC3
// The kept output is redacted across writes and goes past the evidence bound;
// the evidence is what it is without keeping.
func TestCheckOutputKeepsTheRedactedStreamPastTheEvidenceBound(t *testing.T) {
	const secret = "check-SECRET-7731"
	logs := &memoryLogs{}
	tap := newCheckOutputTap(context.Background(), logs, "run")
	stdout, stderr := checkCaptures(t, secret)
	tap.keeper()(stdout, stderr)
	plain, _ := checkCaptures(t, secret)
	long := bytes.Repeat([]byte("o"), 3*events.MaxGateStream)
	for _, capture := range []*CheckCapture{stdout, plain} {
		for _, data := range [][]byte{long, []byte("a check-SEC"), []byte("RET-7731 b check-SECRET-"), []byte("7731")} {
			if _, err := capture.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	payloads := tap.finish()
	if len(payloads) != 1 {
		t.Fatalf("payloads = %#v", payloads)
	}
	p := payloads[0]
	if p.Type != events.ArtifactTestOutput || p.Stream != events.Stdout || !p.RedactionsApplied || p.Truncated {
		t.Fatalf("payload = %#v", p)
	}
	kept := logs.contents()[0]
	if bytes.Contains([]byte(kept), []byte(secret)) || len(kept) <= len(long) || !bytes.HasPrefix([]byte(kept), long) {
		t.Fatalf("kept %d bytes, tail %q", len(kept), kept[len(long):])
	}
	got, gotOmitted := stdout.Finish()
	want, wantOmitted := plain.Finish()
	if !bytes.Equal(got, want) || gotOmitted != wantOmitted || len(got) != events.MaxGateStream {
		t.Fatalf("evidence changed: %d/%d and %d/%d", len(got), gotOmitted, len(want), wantOmitted)
	}
}

// roadmap: F3.5a-AC4
func TestCheckOutputFailuresAreRecordedAndLeaveTheCaptureAlone(t *testing.T) {
	for name, logs := range map[string]*memoryLogs{"begin": {failBegin: true}, "write": {failWrite: true}, "full": {noRoom: true}} {
		tap := newCheckOutputTap(context.Background(), logs, "run")
		stdout, stderr := checkCaptures(t)
		tap.keeper()(stdout, stderr)
		if n, err := stderr.Write([]byte("boom")); n != 4 || err != nil {
			t.Fatalf("%s: write = %d, %v", name, n, err)
		}
		payloads := tap.finish()
		if len(payloads) != 1 {
			t.Fatalf("%s: payloads = %#v", name, payloads)
		}
		p := payloads[0]
		wantFailure := events.ArtifactFailureWriteFailed
		if name == "full" {
			wantFailure = ""
		}
		if p.Type != events.ArtifactTestOutput || p.Failure != wantFailure || !p.Truncated || p.OmittedBytes != 4 || p.SizeBytes != 0 {
			t.Fatalf("%s: payload = %#v", name, p)
		}
		if data, omitted := stderr.Finish(); string(data) != "boom" || omitted != 0 {
			t.Fatalf("%s: evidence = %q, %d", name, data, omitted)
		}
	}
}

// An abandoned command may write, or hand over its captures, after the call was
// sealed: nothing more is stored.
func TestCheckOutputTakesNothingAfterItIsSealed(t *testing.T) {
	logs := &memoryLogs{}
	tap := newCheckOutputTap(context.Background(), logs, "run")
	stdout, stderr := checkCaptures(t, "never-printed-secret")
	tap.keeper()(stdout, stderr)
	_, _ = stdout.Write([]byte("partial")) // held back by the redactor until finish
	if got := tap.finish(); len(got) != 1 || logs.contents()[0] != "partial" {
		t.Fatalf("payloads = %#v, kept %q", got, logs.contents())
	}
	_, _ = stdout.Write([]byte("late output of an abandoned command"))
	tap.write(events.Stderr, []byte("late"))
	if got := logs.contents(); len(got) != 1 || got[0] != "partial" {
		t.Fatalf("kept after finish: %q", got)
	}
	unused := newCheckOutputTap(context.Background(), logs, "run")
	if got := unused.finish(); len(got) != 0 {
		t.Fatalf("a call without a command stored %#v", got)
	}
	late, lateErr := checkCaptures(t)
	unused.keep(late, lateErr)
	_, _ = late.Write([]byte("x"))
	if len(logs.contents()) != 1 {
		t.Fatalf("captures taken after finish: %q", logs.contents())
	}
}

func TestCheckOutputIsNotKeptWhenOffOrMarked(t *testing.T) {
	if newCheckOutputTap(context.Background(), nil, "run").keeper() != nil {
		t.Fatal("kept without a store")
	}
	if newCheckOutputTap(withoutCheckOutput(context.Background()), &memoryLogs{}, "run").keeper() != nil {
		t.Fatal("kept for a marked check")
	}
}
