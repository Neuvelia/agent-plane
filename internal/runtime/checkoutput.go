package runtime

import (
	"context"
	"sync"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// The complete output of a test_command check (F3.5a, ADR-0099) is kept through
// the same port and tap as a Shell log. Its bytes come from the CheckCapture,
// so they are redacted exactly as the evidence is, before the evidence bound.

type noCheckOutputKey struct{}

// withoutCheckOutput marks the context of a check whose output is not kept: the
// golden proof, which artifact_recorded could not tell from the baseline.
func withoutCheckOutput(ctx context.Context) context.Context {
	return context.WithValue(ctx, noCheckOutputKey{}, true)
}

// checkOutputTap keeps the artifacts of one call of a check. A nil tap (option
// off) ignores every call.
type checkOutputTap struct {
	mu       sync.Mutex // guards tap, captures and closed
	tap      *shellLogTap
	captures map[events.Stream]*CheckCapture
	closed   bool
}

func newCheckOutputTap(ctx context.Context, store ShellLogs, runID events.RunID) *checkOutputTap {
	if store == nil || ctx.Value(noCheckOutputKey{}) != nil {
		return nil
	}
	return &checkOutputTap{tap: &shellLogTap{logs: store, runID: runID, kind: events.ArtifactTestOutput, streams: map[events.Stream]*shellLogState{}}}
}

// keeper is the value of ExecutionObservation.KeepCheckOutput.
func (t *checkOutputTap) keeper() func(stdout, stderr *CheckCapture) {
	if t == nil {
		return nil
	}
	return t.keep
}

// keep takes the two captures of the command; a later call changes nothing.
func (t *checkOutputTap) keep(stdout, stderr *CheckCapture) {
	captures := map[events.Stream]*CheckCapture{events.Stdout: stdout, events.Stderr: stderr}
	t.mu.Lock()
	taken := t.closed || t.captures != nil
	if !taken {
		t.captures = captures
	}
	t.mu.Unlock()
	if taken {
		return
	}
	for stream, capture := range captures {
		capture.keepWith(func(data []byte) { t.write(stream, data) })
	}
}

func (t *checkOutputTap) write(stream events.Stream, data []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.tap.write(stream, data)
	}
}

// finish flushes the redactor tails, also of a command that was abandoned, then
// seals the artifacts. The captures take no byte after this.
func (t *checkOutputTap) finish() []events.ArtifactRecordedPayload {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	captures := t.captures
	t.mu.Unlock()
	// Outside mu: Finish writes the tail through write, which takes it.
	for _, capture := range captures {
		capture.Finish()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	return t.tap.finish(func(stream events.Stream) bool { return captures[stream].redacted() })
}
