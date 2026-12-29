package main

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
)

const promptOnly = `schema_version: 0
id: prompt-only
inputs: {}
nodes:
  ask:
    type: human
    config: {prompt: ship it}
    outputs: {decision: {type: string}}
edges: []
outputs: {}
`

// endedPrompt runs a graph whose prompt reads end of input at once. after is the
// prompt's wait for a cancellation.
func endedPrompt(ctx context.Context, t *testing.T, after func(time.Duration) <-chan time.Time) finishedRun {
	t.Helper()
	def, err := yamlgraph.Parse([]byte(promptOnly))
	if err != nil {
		t.Fatal(err)
	}
	decisions := cliDecisions{prompt: bufio.NewReader(strings.NewReader("")), out: io.Discard, turn: make(chan struct{}, 1), wait: hangupWait{after: after}}
	options := rt.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 1, Decisions: decisions}
	result, err := rt.Run(ctx, def, nil, shell.Executor{}, options)
	if err != nil {
		t.Fatal(err)
	}
	return finishedRun{result: result}
}

// A closing terminal ends the input before its signal cancels the run: the run
// is cancelled, not failed (#509).
// roadmap: F3.4-AC1
func TestPromptEndOfInputBeforeTheSignalCancelsTheRun(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	// The signal arrives only once the prompt is waiting after its end of input.
	done := endedPrompt(ctx, t, func(time.Duration) <-chan time.Time {
		cancel(run.CancelCause{Reason: run.CancelInterrupt})
		return nil
	})
	if done.result.State != run.RunCancelled || done.result.Reason != run.CancelInterrupt {
		t.Fatalf("run %s (%s), want cancelled (interrupt)", done.result.State, done.result.Reason)
	}
	if code := runExitCode(done); code != exitInterrupted {
		t.Fatalf("exit %d, want %d", code, exitInterrupted)
	}
}

// Ctrl+D with no signal stays a failure once the wait is over.
func TestPromptEndOfInputWithoutASignalFailsTheRun(t *testing.T) {
	var waited time.Duration
	done := endedPrompt(context.Background(), t, func(wait time.Duration) <-chan time.Time {
		waited = wait
		over := make(chan time.Time, 1)
		over <- time.Time{}
		return over
	})
	if done.result.State != run.RunFailed || runExitCode(done) != exitRun {
		t.Fatalf("run %s, exit %d, want failed, %d", done.result.State, runExitCode(done), exitRun)
	}
	if waited != hangupGrace {
		t.Fatalf("waited %s, want %s", waited, hangupGrace)
	}
}

// Only a complete line is an answer: what was typed before the terminal closed
// must not decide anything.
// roadmap: F3.4-AC1
func TestPromptIgnoresAnAnswerCutByTheEndOfInput(t *testing.T) {
	over := make(chan time.Time)
	close(over)
	for input, want := range map[string]struct{ decided, approve bool }{
		"y": {}, "yes": {}, "n": {}, "maybe\ny": {},
		"y\n": {true, true}, "n\n": {true, false},
	} {
		decisions := cliDecisions{prompt: bufio.NewReader(strings.NewReader(input)), out: io.Discard, turn: make(chan struct{}, 1), wait: hangupWait{after: func(time.Duration) <-chan time.Time { return over }}}
		decision, err := decisions.Decide(context.Background(), run.ApprovalRequest{NodeID: "ask"})
		if (err == nil) != want.decided || decision.Approve != want.approve {
			t.Errorf("input %q: %+v, %v", input, decision, err)
		}
	}
}
